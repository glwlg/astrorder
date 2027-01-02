package ops

import (
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type mockOpsServer struct {
	srv *httptest.Server

	mu    sync.Mutex
	calls map[string]int
}

func newMockOpsServer() *mockOpsServer {
	m := &mockOpsServer{
		calls: make(map[string]int),
	}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		m.mu.Lock()
		m.calls[key]++
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		// 1. Monitor
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agent/invoke":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			capName, _ := body["capability"].(string)
			m.record("cap:" + capName)
			switch capName {
			case "swarm.telemetry.get":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"active_workers": 6,
					"queue_depth":    2,
					"uptime_sec":     4820,
				})
			case "swarm.sos.list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []api.SwarmSOSItem{
						{
							ID:         "sos-1",
							Key:        "worker-alpha",
							SessionKey: "agy-1::sess-sos-9",
							Title:      "GPU 节点响应超时",
							Message:    "检测到连续 3 次心跳超时，需要人工介入",
							Severity:   "high",
							Status:     "open",
							CreatedAt:  "2026-12-28T07:00:00Z",
						},
					},
				})
			case "swarm.sos.resolve":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			default:
				http.Error(w, "unknown capability", http.StatusBadRequest)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workspace-watches":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WorkspaceWatchRule{
					{
						ID:           "ww-1",
						Name:         "Build Failure Watch",
						Workspace:    "/repo/astrorder",
						ConnectionID: "local",
						Patterns:     []string{"*.log", "Makefile"},
						Enabled:      true,
						Action:       "notify_agent",
						SessionKey:   "agy-1::sess-watch-1",
					},
				},
			})

		// 2. Accounts (AGY + Codex + Grok)
		case r.URL.Path == "/api/v1/agy-accounts/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AccountTarget{
					{ID: "local", Name: "Local Host"},
					{ID: "ssh-dev", Name: "Dev Server"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agy-accounts":
			if r.URL.Query().Get("account_id") != "" {
				_ = json.NewEncoder(w).Encode(api.AgyQuota{
					Plan:         "Ultra",
					TierID:       "tier-pro",
					AccountLabel: "Primary AGY",
					Groups: []api.AgyQuotaGroup{
						{
							Name: "Gemini 3 Pro",
							Buckets: []api.AgyQuotaBucket{
								{ID: "b1", Name: "5h Window", Window: "5h", RemainingFraction: 0.84},
								{ID: "b2", Name: "Weekly Cap", Window: "7d", RemainingFraction: 0.62},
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
					{ID: "agy-acc-1", Name: "AGY Primary", Email: "alpha@example.com", AuthMode: "oauth", Current: true},
					{ID: "agy-acc-2", Name: "AGY Backup", Email: "beta@example.com", AuthMode: "oauth", Current: false},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agy-accounts":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			act, _ := body["action"].(string)
			m.record("agy:" + act)
			_ = json.NewEncoder(w).Encode(api.AccountSwitchResult{AccountID: "agy-acc-2", Restarted: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agy-accounts/import":
			_ = json.NewEncoder(w).Encode(map[string]any{"account_id": "agy-acc-3"})
		case r.URL.Path == "/api/v1/agent-accounts/codex/targets" || r.URL.Path == "/api/v1/agent-accounts/grok/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AccountTarget{{ID: "local", Name: "Local Host"}},
			})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/agent-accounts/codex" || r.URL.Path == "/api/v1/agent-accounts/grok"):
			if r.URL.Query().Get("account_id") != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"remaining_pct": 91.0,
					"weekly_pct":    77.0,
				})
				return
			}
			if r.URL.Query().Get("environment_id") != "" {
				_ = json.NewEncoder(w).Encode(api.PlatformAccountState{
					CurrentAccountID: "cx-1",
					QuotaSupported:   true,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgyAccount{
					{ID: "cx-1", Name: "Codex Main", Email: "codex1@example.com", Current: true},
					{ID: "cx-2", Name: "Codex Pool B", Email: "codex2@example.com", Current: false},
				},
			})
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/agent-accounts/codex/import" || r.URL.Path == "/api/v1/agent-accounts/grok/import"):
			_ = json.NewEncoder(w).Encode(map[string]any{"account_id": "cx-imported-1"})
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/agent-accounts/codex" || r.URL.Path == "/api/v1/agent-accounts/grok"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			act, _ := body["action"].(string)
			m.record("codex:" + act)
			_ = json.NewEncoder(w).Encode(api.AccountSwitchResult{AccountID: "cx-2", Restarted: false})

		// 3. Analytics (live Direct Session Usage + CLI Agent Usage + legacy Gateway)
		case r.URL.Path == "/api/v1/analytics/config":
			_ = json.NewEncoder(w).Encode(api.AnalyticsGatewayConfig{
				GatewayType:   "magpie",
				InferenceURL:  "http://lan-gateway:8080/v1",
				ManagementURL: "http://lan-gateway:8080/manage",
				MaskedKey:     "sk-****99",
			})
		case r.URL.Path == "/api/v1/analytics/usage":
			q := r.URL.Query()
			if q.Get("source") == "sessions" {
				rangeVal := q.Get("range")
				if rangeVal == "" {
					rangeVal = "7d"
				}
				surfVal := q.Get("surface")
				if surfVal == "" {
					surfVal = "all"
				}
				connVal := q.Get("connection_id")
				if connVal == "" {
					connVal = "all"
				}
				m.record("analytics:sessions:" + rangeVal + ":" + surfVal + ":" + connVal)

				days := []api.DirectUsageDay{
					{Date: "2026-12-22", Requests: 1120, TotalTokens: 280000000, InputTokens: 12000000, OutputTokens: 3200000, CacheReadInputTokens: 264800000},
					{Date: "2026-12-23", Requests: 1380, TotalTokens: 345000000, InputTokens: 14500000, OutputTokens: 3800000, CacheReadInputTokens: 326700000},
					{Date: "2026-12-24", Requests: 1210, TotalTokens: 318000000, InputTokens: 13000000, OutputTokens: 3500000, CacheReadInputTokens: 301500000},
					{Date: "2026-12-25", Requests: 1590, TotalTokens: 410000000, InputTokens: 17000000, OutputTokens: 4100000, CacheReadInputTokens: 388900000},
					{Date: "2026-12-26", Requests: 1420, TotalTokens: 392000000, InputTokens: 16400000, OutputTokens: 3900000, CacheReadInputTokens: 371700000},
					{Date: "2026-12-27", Requests: 1650, TotalTokens: 478600000, InputTokens: 20500000, OutputTokens: 4400000, CacheReadInputTokens: 453700000},
					{Date: "2026-12-28", Requests: 1304, TotalTokens: 496400000, InputTokens: 19000000, OutputTokens: 3400000, CacheReadInputTokens: 474000000},
				}
				if rangeVal == "today" {
					days = []api.DirectUsageDay{
						{Date: "2026-12-28", Requests: 1304, TotalTokens: 478600000, InputTokens: 19000000, OutputTokens: 3400000, CacheReadInputTokens: 456200000},
					}
				}
				_ = json.NewEncoder(w).Encode(api.DirectUsageResponse{
					GatewayType:  "sessions",
					Bucket:       "day",
					Range:        rangeVal,
					Surface:      surfVal,
					ConnectionID: connVal,
					Summary: api.DirectUsageSummary{
						TotalTokens:              2720000000,
						InputTokens:              112400000,
						OutputTokens:             26300000,
						CachedInputTokens:        2581300000,
						CacheReadInputTokens:     2581300000,
						CacheCreationInputTokens: 12400,
						ReasoningOutputTokens:    18400000,
						Requests:                 9674,
						Errors:                   7,
						CacheHitRate:             0.949,
						EstimatedCostUSD:         42.85,
						ActiveSessions:           75,
						ActiveAgents:             5,
						ActiveServers:            2,
					},
					Days: days,
					Models: []api.DirectUsageModelRow{
						{Provider: "anthropic", Model: "claude-opus-4", Requests: 5120, TotalTokens: 1840000000, InputTokens: 71000000, OutputTokens: 17000000, CacheReadInputTokens: 1752000000, ShareRatio: 0.6765},
						{Provider: "google", Model: "gemini-3-pro", Requests: 4554, TotalTokens: 880000000, InputTokens: 41400000, OutputTokens: 9300000, CacheReadInputTokens: 829300000, ShareRatio: 0.3235},
					},
					DirectAgents: []api.DirectUsageAgentRow{
						{AgentID: "agy-local", Name: "Antigravity Local", Kind: "antigravity", ConnectionID: "local", ConnectionName: "本机", Sessions: 48, Requests: 6400, TotalTokens: 1900000000, InputTokens: 80000000, OutputTokens: 18000000, CacheReadInputTokens: 1802000000, CacheHitRate: 0.957, ShareRatio: 0.6985},
						{AgentID: "codex-gpu", Name: "Codex GPU", Kind: "codex", ConnectionID: "ssh-gpu-1", ConnectionName: "GPU 服务器", Sessions: 27, Requests: 3274, TotalTokens: 820000000, InputTokens: 32400000, OutputTokens: 8300000, CacheReadInputTokens: 779300000, CacheHitRate: 0.931, ShareRatio: 0.3015},
					},
					DirectSessions: []api.DirectUsageSessionRow{
						{SessionID: "sess-top-1", AgentID: "agy-local", AgentName: "Antigravity Local", AgentKind: "antigravity", ConnectionID: "local", ConnectionName: "本机", Title: "MyGo Analytics Parity", Workspace: "/repo/astrorder", Model: "claude-opus-4", UpdatedAt: "2026-12-28T07:55:00Z", Requests: 420, InputTokens: 12400, OutputTokens: 380000, CacheReadInputTokens: 478200000, TotalTokens: 478600000},
						{SessionID: "sess-top-2", AgentID: "codex-gpu", AgentName: "Codex GPU", AgentKind: "codex", ConnectionID: "ssh-gpu-1", ConnectionName: "GPU 服务器", Title: "GPU Kernel Benchmark", Workspace: "/srv/bench", Model: "gemini-3-pro", UpdatedAt: "2026-12-28T07:20:00Z", Requests: 215, InputTokens: 9800, OutputTokens: 210000, CacheReadInputTokens: 240000000, TotalTokens: 240219800},
					},
					Servers: []api.UsageServerOption{
						{ID: "local", Name: "本机"},
						{ID: "ssh-gpu-1", Name: "GPU 服务器"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_cost":     18.75,
				"total_tokens":   2450000,
				"total_requests": 412,
				"by_model": []map[string]any{
					{"model": "claude-opus-4", "requests": 180, "total_tokens": 1400000, "cost": 12.4},
					{"model": "gemini-3-pro", "requests": 232, "total_tokens": 1050000, "cost": 6.35},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agent/usage":
			rng := r.URL.Query().Get("range")
			if rng == "" {
				rng = "7d"
			}
			m.record("agent-usage:" + rng)
			_ = json.NewEncoder(w).Encode(api.AgentUsageReport{
				Range: rng,
				Summary: api.AgentUsageSummary{
					Calls:        716,
					Succeeded:    702,
					Failed:       14,
					ActiveAgents: 4,
				},
				Agents: []api.AgentUsageAgentRow{
					{AgentID: "agy-cli", Name: "Antigravity CLI", Runtime: "cli", Calls: 512, Succeeded: 506, Failed: 6},
					{AgentID: "", Name: "", Runtime: "http", Calls: 204, Succeeded: 196, Failed: 8},
				},
				Capabilities: []api.AgentUsageCapabilityRow{
					{Capability: "browser.cdp", Calls: 340, Succeeded: 336, Failed: 4},
					{Capability: "swarm.telemetry.get", Calls: 180, Succeeded: 176, Failed: 4},
				},
				Recent: []api.AgentUsageRecentRow{
					{OccurredAt: "2026-12-28T07:59:12Z", AgentID: "agy-cli", Name: "Antigravity CLI", Runtime: "cli", Capability: "browser.cdp", Success: true, DurationMS: 142},
					{OccurredAt: "2026-12-28T07:58:00Z", AgentID: "codex-cli", Name: "Codex CLI", Runtime: "cli", Capability: "repo.grep", Success: false, DurationMS: 1850},
				},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/messages"):
			sessID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/sessions/"), "/messages")
			agentID := r.URL.Query().Get("agent_id")
			m.record("messages:" + sessID)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.Message{
					{ID: "m1-" + sessID, SessionID: sessID, AgentID: agentID, Role: "user", Kind: "message", Text: "检查 " + sessID + " 运行状态"},
					{ID: "m2-" + sessID, SessionID: sessID, AgentID: agentID, Role: "assistant", Kind: "message", Text: "已完成 " + sessID + " 实时健康检查"},
				},
				"next_cursor": "",
			})
		case r.URL.Path == "/api/v1/analytics/quotas":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"anthropic_remaining_pct": 82.0,
				"openai_remaining_pct":    64.0,
			})
		case r.URL.Path == "/api/v1/model-sync/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.CapabilityTarget{
					{ID: "local", Name: "Local Workstation", Kind: "local", State: "online", Agents: []string{"agy", "codex"}},
				},
			})

		// 4. Digest
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/digest/templates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.DigestTemplate{
					{ID: "tpl-exec", Name: "高管周报模板", Builtin: true},
					{ID: "tpl-eng", Name: "研发日报模板", Builtin: true},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/digest/collect":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"item_id": "it-1", "title": "MyGo Ops Suite", "selected": true},
					{"item_id": "it-2", "title": "Fix race condition", "selected": true},
				},
				"item_count": 2,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/digest/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"title":    "2026-12-28 研发简报",
				"model":    "gemini-3-pro",
				"markdown": "# 今日重点交付\n\n- 完成 **MyGo Ops Suite** 11 个工作区\n- 通过全部 `-race` 并发验证",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/digest/history":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.DigestHistoryRecord{
					{
						ID:           "dg-1",
						Title:        "上周研发汇总",
						TemplateName: "高管周报模板",
						From:         "2026-12-21",
						To:           "2026-12-27",
						Markdown:     "## 上周进展\n\n- 完成 Wave A 基础桥梁",
						Model:        "claude-opus-4",
						ItemCount:    12,
						CreatedAt:    "2026-12-27T18:00:00Z",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/digest/history":
			_ = json.NewEncoder(w).Encode(api.DigestHistoryRecord{
				ID:       "dg-2",
				Title:    "2026-12-28 研发简报",
				Markdown: "# 今日重点交付",
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/digest/history":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// 5. Learning Radar
		case r.URL.Path == "/api/v1/learning/overview":
			_ = json.NewEncoder(w).Encode(api.LearningOverviewResponse{
				MentorBot: &api.BotSummary{ID: "bot-mentor", Name: "架构导师"},
				Stats: api.LearningOverviewStats{
					PendingCount:   4,
					DueReviewCount: 2,
					LearningCount:  1,
					MasteredCount:  7,
					ProjectCount:   3,
					WeeklyNewCount: 2,
				},
				LatestRun: &api.LearningScanRun{
					ID:             "scan-0",
					Status:         "completed",
					EvidenceCount:  18,
					NewTopicsCount: 2,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/learning/topics":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.LearningTopic{
					{
						ID:               "lt-1",
						Title:            "MyGo Immediate-Mode Layout",
						Category:         "blackbox_code",
						Priority:         "high",
						Status:           "review_due",
						EstimatedMinutes: 15,
						ProjectName:      "astrorder",
						Workspace:        "/repo/astrorder",
						WhyNow:           "频繁调整 Scroll 与 Grow 约束",
						KeyPoints:        []string{"MinHeight(0) 避免溢出", "Key 保持状态稳定"},
						Evidence:         []api.LearningEvidenceItem{{Kind: "commit", Label: "fix scroll clip", Snippet: "MinHeight(0)"}},
						OccurrenceCount:  4,
						Review:           api.LearningReviewState{Stage: 2, IntervalDays: 7, PassCount: 2, FuzzyCount: 1},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/learning/scans":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":  true,
				"run": api.LearningScanRun{ID: "scan-2", Status: "completed", EvidenceCount: 25, NewTopicsCount: 3},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/learning/topics/lt-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"topic": api.LearningTopic{ID: "lt-1", Title: "MyGo Immediate-Mode Layout", Status: "mastered"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/learning/topics/lt-1/study":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_key": "agy-1::study-sess-42",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/learning/topics/lt-1/review":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"topic": api.LearningTopic{ID: "lt-1", Title: "MyGo Immediate-Mode Layout", Status: "mastered", Review: api.LearningReviewState{Stage: 3, IntervalDays: 14, PassCount: 3}},
			})

		// 6. Backups
		case r.URL.Path == "/api/v1/backups/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BackupTarget{
					{ID: "bt-1", Kind: "local", Name: "Local SQLite", State: "online", ConnectionID: "local"},
				},
				"default_destination_dir": "/var/backups/astrorder",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/backups/jobs":
			okStatus := "success"
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BackupJob{
					{
						ID:             "bj-1",
						Name:           "Nightly Workspace Backup",
						ConnectionID:   "local",
						SourcePath:     "/repo/data",
						DestinationDir: "/var/backups/astrorder",
						ScheduleMode:   "daily",
						LastStatus:     &okStatus,
						VersionCount:   1,
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/jobs":
			_ = json.NewEncoder(w).Encode(api.BackupJob{ID: "bj-2", Name: "Ad-hoc Backup", ScheduleMode: "manual"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/jobs/bj-1/run":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": api.BackupVersion{
					ID:            "bv-2",
					JobID:         "bj-1",
					VersionNumber: 2,
					VersionLabel:  "v2-manual",
					TriggerKind:   "manual",
					Status:        "success",
					FileCount:     42,
					TotalBytes:    204800,
					ExistsOnDisk:  true,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/backups/jobs/bj-1/versions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BackupVersion{
					{
						ID:            "bv-1",
						JobID:         "bj-1",
						VersionNumber: 1,
						VersionLabel:  "v1-nightly",
						TriggerKind:   "scheduled",
						Status:        "success",
						FileCount:     38,
						TotalBytes:    196608,
						LocalPath:     "/var/backups/astrorder/v1",
						ExistsOnDisk:  true,
						CreatedAt:     "2026-12-28T03:00:00Z",
					},
				},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/backups/versions/") && strings.HasSuffix(r.URL.Path, "/restore"):
			verID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/backups/versions/"), "/restore")
			_ = json.NewEncoder(w).Encode(api.BackupRestorePlan{
				VersionID:    verID,
				ConnectionID: "local",
				TargetPath:   "/repo/data",
				SourceKind:   "dir",
				Confirmation: "confirm-sha256-" + verID,
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/backups/versions/") && strings.HasSuffix(r.URL.Path, "/restore"):
			var body struct {
				Confirmation string `json:"confirmation"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if strings.TrimSpace(body.Confirmation) == "" {
				http.Error(w, "missing confirmation", http.StatusConflict)
				return
			}
			m.record("backup:restore")
			_ = json.NewEncoder(w).Encode(map[string]any{"file_count": 42, "hook_status": "skipped"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/backups/jobs/"):
			m.record("backup:delete")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// 7. Bastion SSH
		case r.URL.Path == "/api/v1/ext/bastion-ssh/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true, "policy": "manual"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/ext/bastion-ssh/config":
			var cfg api.BastionConfig
			_ = json.NewDecoder(r.Body).Decode(&cfg)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "config": cfg})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{
					{
						ID:             "bs-1",
						Title:          "prod-k8s-master",
						Host:           "10.0.1.12",
						Port:           22,
						Username:       "ops",
						State:          "connected",
						BoundAgentID:   "agy-1",
						BoundSessionID: "sess-bst-1",
					},
				},
			})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1/tail":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "output": "ops@prod-k8s-master:~$ uptime\n 14:22:10 up 45 days"})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1/exec":
			_ = json.NewEncoder(w).Encode(api.BastionExecResult{
				RunID:      "run-1",
				SessionID:  "bs-1",
				OK:         true,
				Command:    "uname -a",
				Risk:       "readonly",
				Decision:   "approved",
				Output:     "Linux prod-k8s-master 6.8.0",
				ExitCode:   0,
				DurationMS: 42,
			})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1/interrupt" || r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/approvals":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionApprovalItem{
					{
						ID:           "ap-1",
						SessionID:    "bs-1",
						SessionTitle: "prod-k8s-master",
						Host:         "10.0.1.12",
						Command:      "systemctl restart nginx",
						Risk:         "write",
						Reason:       "重新加载 SSL 证书",
						CallerAgent:  "ops-bot",
						Status:       "pending",
						CreatedAt:    "2026-12-28T07:01:00Z",
					},
				},
			})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/approvals/ap-1/decide":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"approval": api.BastionApprovalItem{ID: "ap-1", Status: "approved"},
			})
		case r.URL.Path == "/api/v1/ext/bastion-ssh/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionAuditEntry{
					{ID: "ba-1", Timestamp: "2026-12-28T06:50:00Z", SessionID: "bs-1", Command: "df -h", Risk: "readonly", Decision: "approved", ExitCode: 0, DurationMS: 18},
				},
			})

		// 8. Colab Compute
		case r.URL.Path == "/api/v1/ext/colab-compute/overview" || r.URL.Path == "/api/v1/ext/colab-compute/refresh":
			_ = json.NewEncoder(w).Encode(api.ColabOverview{
				PluginEnabled: true,
				Account:       api.ColabAccountStatus{Connected: true, MaskedEmail: "dev***@gmail.com", SubscriptionTier: "Colab Pro+"},
				Quota: &api.ColabQuotaInfo{
					CurrentBalance:        142.5,
					ConsumptionRateHourly: 11.77,
					EstimatedHoursLeft:    12.1,
					AssignmentsCount:      1,
					EligibleGPUs:          []string{"A100", "L4", "T4"},
				},
				Runtimes: []api.ColabRuntimeInstance{
					{
						Endpoint:        "ep-a100-1",
						Accelerator:     "NVIDIA A100-SXM4",
						MachineShape:    "High-RAM",
						ApproxCUPerHour: 11.77,
						ColabWebURL:     "https://colab.research.google.com/drive/mock",
						RelayProtected:  true,
						DriveMounted:    true,
						Telemetry: &api.ColabGPUTelemetry{
							GPUName:     "NVIDIA A100 40GB",
							VRAMUsedMB:  18400,
							VRAMTotalMB: 40960,
							VRAMPercent: 45,
							GPUUtilPct:  78,
						},
					},
				},
				Jobs: []api.ColabComputeJob{
					{ID: "cj-1", Title: "LoRA Finetune", Mode: "script", State: "running", AssignedGPU: "A100", ProgressPct: 60, StageLabel: "Epoch 2/3"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/colab-compute/jobs":
			_ = json.NewEncoder(w).Encode(api.ColabComputeJob{ID: "cj-2", Title: "Eval Run", Mode: "script", State: "queued"})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/ext/colab-compute/jobs/") && strings.HasSuffix(r.URL.Path, "/cancel"):
			m.record("colab:cancel")
			_ = json.NewEncoder(w).Encode(api.ColabComputeJob{ID: "cj-1", Title: "LoRA Finetune", State: "canceled"})
		case r.URL.Path == "/api/v1/ext/colab-compute/runtimes/ep-a100-1/probe":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"telemetry": api.ColabGPUTelemetry{
					GPUName:     "NVIDIA A100 40GB",
					VRAMUsedMB:  22000,
					VRAMTotalMB: 40960,
					VRAMPercent: 54,
					GPUUtilPct:  92,
				},
			})
		case r.URL.Path == "/api/v1/ext/colab-compute/runtimes/ep-a100-1/unassign" || r.URL.Path == "/api/v1/ext/colab-compute/runtimes/unassign-all":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// 9. GitLab CI
		case r.URL.Path == "/api/v1/gitlab/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.GitLabInstance{
					{ID: "gl-1", Name: "Corp GitLab", Host: "gitlab.corp.local", TokenSet: true, Enabled: true, IsDefault: true},
				},
			})
		case r.URL.Path == "/api/v1/gitlab/pipelines":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
				Configured: true,
				Matched:    true,
				Pipelines: []api.GitLabPipelineSummary{
					{ID: 101, Status: "failed", Ref: "main", ShortSHA: "a1b2c3d", CommitTitle: "feat: mygo ops suite", AuthorName: "luwei", Duration: 124, WebURL: "https://gitlab.corp.local/org/app/-/pipelines/101"},
					{ID: 102, Status: "running", Ref: "main", ShortSHA: "e4f5a6b", CommitTitle: "chore: active pipeline", AuthorName: "luwei", WebURL: "https://gitlab.corp.local/org/app/-/pipelines/102"},
				},
			})
		case r.URL.Path == "/api/v1/gitlab/pipelines/101":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelineDetailResponse{
				Pipeline: api.GitLabPipelineSummary{ID: 101, Status: "failed", Ref: "main", ShortSHA: "a1b2c3d", WebURL: "https://gitlab.corp.local/org/app/-/pipelines/101"},
				Stages: []api.GitLabStageGroup{
					{
						Name:   "test",
						Status: "failed",
						Jobs: []api.GitLabJobSummary{
							{ID: 201, Name: "go-test-race", Stage: "test", Status: "failed", Duration: 65, FailureReason: "script_failure", RunnerName: "linux-runner-1"},
						},
					},
				},
			})
		case r.URL.Path == "/api/v1/gitlab/pipelines/102":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelineDetailResponse{
				Pipeline: api.GitLabPipelineSummary{ID: 102, Status: "running", Ref: "main", ShortSHA: "e4f5a6b", WebURL: "https://gitlab.corp.local/org/app/-/pipelines/102"},
				Stages: []api.GitLabStageGroup{
					{
						Name:   "build",
						Status: "running",
						Jobs: []api.GitLabJobSummary{
							{ID: 202, Name: "build-app", Stage: "build", Status: "running", Duration: 30},
						},
					},
				},
			})
		case r.URL.Path == "/api/v1/gitlab/pipelines/101/retry" || r.URL.Path == "/api/v1/gitlab/pipelines/102/cancel" || r.URL.Path == "/api/v1/gitlab/jobs/201/retry":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/gitlab/jobs/201/trace":
			_ = json.NewEncoder(w).Encode(api.GitLabJobTraceResponse{
				JobID:      201,
				TailLines:  4,
				TotalLines: 120,
				Truncated:  true,
				Trace:      "=== RUN TestOps\n--- FAIL: expected 200 got 500\nexit status 1",
			})

		// 10. Web Sentinel
		case r.URL.Path == "/api/v1/ext/web-sentinel/overview":
			_ = json.NewEncoder(w).Encode(api.WebSentinelOverview{
				PluginEnabled:      true,
				TokenConfigured:    true,
				TokenPreview:       "ws-tok-***",
				ExtensionZipReady:  true,
				ExtensionOnline:    true,
				ExtensionTransport: "ws-bridge",
				TrackedSeriesCount: 1,
				ExtensionTabs:      []api.WebSentinelTab{{TabID: 1, Title: "OA 审批中心", URL: "https://oa.corp.local", Active: true}},
				Stats:              api.WebSentinelStats{TotalEvents: 5, TodayEvents: 2, TodosCreated: 1, IMPushes: 3},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ext/web-sentinel/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WebSentinelEvent{
					{
						ID:        "wse-1",
						RuleName:  "OA 预算审批监控",
						Source:    "oa",
						PageTitle: "OA 待办箱",
						Summary:   "新增 1 条 GPU 采购申请待审批",
						Diff:      api.WebSentinelEventDiff{Before: "0 待办", After: "1 待办"},
						Timestamp: "2026-12-28T07:02:00Z",
					},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/ext/web-sentinel/events":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ext/web-sentinel/series":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WebSentinelTrackedSeries{
					{
						Key:          "sku-rtx5090",
						Title:        "RTX 5090 工作站卡",
						Shop:         "JD 自营",
						Unit:         "¥",
						CurrentValue: 16999,
						MinValue:     16999,
						MaxValue:     19999,
						DeltaPercent: -8.5,
						IsAllTimeLow: true,
						Points:       []api.WebSentinelSeriesPoint{{Timestamp: "2026-12-28", Value: 16999}},
					},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/ext/web-sentinel/series/sku-rtx5090":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/ext/web-sentinel/token/ensure":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "ws-fresh-tok", "preview": "ws-fre***"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(api.NoospherePreFlightListResponse{
				OK: true,
				Items: []api.NoospherePreFlightPack{
					{
						ID:                "oa-1",
						Source:            "oa_sentinel",
						ConnectorID:       "web-sentinel",
						ConnectorName:     "OA Sentinel",
						AutonomyLevel:     "L2",
						Status:            "pending",
						Title:             "Q1 算力扩容预算申请",
						Summary:           "申请追加 2 台 A100 节点月度预算",
						TriggeredRedlines: []string{"单笔超 5 万元"},
						DetailFields:      map[string]string{"申请人": "研发部", "金额": "¥68,000"},
						DetailBody:        "- 原预算: ¥40,000\n+ 新预算: ¥68,000",
						Recommendation:    "符合 Q1 训练里程碑，建议批准",
						CreatedAt:         "2026-12-28T07:00:00Z",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/oa-1/act":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"pack": api.NoospherePreFlightPack{ID: "oa-1", Status: "approved"},
			})

		// 11. DBX Viewer & Exec
		case r.URL.Path == "/api/v1/plugins/dbx-status":
			_ = json.NewEncoder(w).Encode(api.DBXStatus{
				Configured:    true,
				Reachable:     true,
				Authenticated: true,
				UpstreamURL:   "http://127.0.0.1:8899",
				BasePath:      "/api/v1/plugins/dbx/",
			})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connections": []api.DBXConnection{
					{ID: "db-1", Name: "Analytics PG", DBType: "postgres", Database: "metrics", Schema: "public", IsProd: false},
				},
			})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/databases":
			_ = json.NewEncoder(w).Encode(map[string]any{"databases": []string{"metrics", "archive"}})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/schemas":
			_ = json.NewEncoder(w).Encode(map[string]any{"schemas": []string{"public", "audit"}})
		case r.URL.Path == "/api/v1/plugins/dbx-exec/bindings":
			_ = json.NewEncoder(w).Encode(map[string]any{"bindings": []map[string]any{{"project": "astrorder-core"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/plugins/dbx-exec/query":
			_ = json.NewEncoder(w).Encode(api.DBXQueryResult{
				OK:             true,
				QueryID:        "q-exec-99",
				ConnectionID:   "db-1",
				Database:       "metrics",
				Schema:         "public",
				TotalElapsedMs: 14,
				Results: []api.DBXStatementResult{
					{
						Index:     0,
						RowCount:  2,
						ElapsedMs: 14,
						Columns: []api.DBXColumnMeta{
							{Name: "service", DataType: "text"},
							{Name: "qps", DataType: "int4"},
						},
						Rows: [][]any{
							{"gateway", float64(1280)},
							{"sentinel", float64(420)},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/plugins/dbx-exec/cancel":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		default:
			http.Error(w, "unhandled: "+r.Method+" "+r.URL.String(), http.StatusNotFound)
		}
	}))
	return m
}

func (m *mockOpsServer) close() {
	m.srv.Close()
}

func (m *mockOpsServer) record(key string) {
	m.mu.Lock()
	m.calls[key]++
	m.mu.Unlock()
}

func (m *mockOpsServer) count(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[key]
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

func newOpsTester(t *testing.T, view func(), w, h int) *ui.Tester {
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
	t.Fatalf("timed out waiting for %s; rendered texts=%v", desc, tt.Texts())
}

// 1. Render ALL 11 ops sub-views in BOTH Light & Dark themes with zero panics and live badges.
func TestAll11OpsViewsLightAndDarkThemes(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	tabs := []struct {
		tab        string
		expectText string
	}{
		{state.OpsTabMonitor, "多会话矩阵"},
		{state.OpsTabAccounts, "AGY Primary"},
		{state.OpsTabAnalytics, "claude-opus-4"},
		{state.OpsTabDigest, "上周研发汇总"},
		{state.OpsTabLearning, "MyGo Immediate-Mode Layout"},
		{state.OpsTabBackups, "Nightly Workspace Backup"},
		{state.OpsTabBastion, "prod-k8s-master"},
		{state.OpsTabColab, "NVIDIA A100-SXM4"},
		{state.OpsTabGitLab, "go-test-race"},
		{state.OpsTabWebSentinel, "Q1 算力扩容预算申请"},
		{state.OpsTabDBX, "Analytics PG"},
	}

	for _, dark := range []bool{false, true} {
		modeName := "light"
		if dark {
			modeName = "dark"
		}
		t.Run(modeName, func(t *testing.T) {
			st := state.NewStore()
			st.SetDark(dark)
			seedMonitorTestStore(st)
			client := api.NewClientWithHTTP(mock.srv.URL, "ops-test-token", mock.srv.Client())
			page := NewPage(st, client, Callbacks{})

			tt := newOpsTester(t, func() {
				c := ui.Current()
				c.SetTheme(theme.UITheme(dark))
				page.View()
			}, 1360, 1400)

			// Verify rail groups and initial monitor multi-session matrix load
			waitUntil(t, tt, "rail groups & initial monitor load", func() bool {
				return tt.HasText("运营治理") && tt.HasText("开发者插件") && tt.HasText("多会话矩阵") && tt.HasText("矩阵活跃任务 A")
			})

			for _, tc := range tabs {
				page.SetTab(tc.tab)
				waitUntil(t, tt, "tab "+tc.tab+" expect "+tc.expectText, func() bool {
					return tt.HasText(tc.expectText)
				})
			}

			// Verify alias routing via SetTab
			page.SetTab("sentinel")
			if page.ActiveTab() != state.OpsTabWebSentinel {
				t.Fatalf("SetTab(sentinel) => %q, want %q", page.ActiveTab(), state.OpsTabWebSentinel)
			}
			page.SetTab("dbx-viewer")
			if page.ActiveTab() != state.OpsTabDBX {
				t.Fatalf("SetTab(dbx-viewer) => %q, want %q", page.ActiveTab(), state.OpsTabDBX)
			}
		})
	}
}

// seedMonitorTestStore populates representative multi-session state (including active, waiting_approval,
// pinned, recent, and one ephemeral session that must be filtered out).
func seedMonitorTestStore(st *state.Store) {
	st.Update(func(s *state.State) {
		s.Agents["agy-1"] = api.Agent{ID: "agy-1", Kind: "antigravity", Name: "Antigravity Local"}
		s.Agents["codex-1"] = api.Agent{ID: "codex-1", Kind: "codex", Name: "Codex GPU"}
		sessions := []api.Session{
			{ID: "sess-run-1", AgentID: "agy-1", Title: "矩阵活跃任务 A", Workspace: "/repo/astrorder/frontend", Status: "running", Live: true, UpdatedAt: "2026-12-28T07:59:00Z", ConnectionID: "local", SelectedModel: "claude-opus-4"},
			{ID: "sess-wait-2", AgentID: "codex-1", Title: "等待审批部署 B", Workspace: "/srv/prod/deploy", Status: "waiting_approval", UpdatedAt: "2026-12-28T07:58:00Z", ConnectionID: "ssh-gpu-1", SelectedModel: "gemini-3-pro"},
			{ID: "sess-pin-3", AgentID: "agy-1", Title: "置顶架构设计 C", Workspace: "/repo/astrorder/mygo", Status: "idle", UpdatedAt: "2026-12-28T07:40:00Z", ConnectionID: "local"},
			{ID: "sess-rec-4", AgentID: "agy-1", Title: "近期会话 D", Workspace: "/repo/docs", Status: "idle", UpdatedAt: "2026-12-28T07:35:00Z", ConnectionID: "local"},
			{ID: "sess-rec-5", AgentID: "codex-1", Title: "近期会话 E", Workspace: "/srv/ml", Status: "idle", UpdatedAt: "2026-12-28T07:30:00Z", ConnectionID: "ssh-gpu-1"},
			{ID: "sess-rec-6", AgentID: "agy-1", Title: "近期会话 F", Workspace: "/repo/tools", Status: "idle", UpdatedAt: "2026-12-28T07:25:00Z", ConnectionID: "local"},
			{ID: "sess-extra-7", AgentID: "codex-1", Title: "候选扩展会话 G", Workspace: "/srv/extra", Status: "idle", UpdatedAt: "2026-12-28T07:10:00Z", ConnectionID: "ssh-gpu-1"},
			{ID: "sess-ephem-8", AgentID: "agy-1", Title: "隐藏伴星会话", Ephemeral: true, Status: "running", UpdatedAt: "2026-12-28T08:00:00Z", ConnectionID: "local"},
		}
		for _, sess := range sessions {
			s.Sessions[sess.Key()] = sess
		}
		s.SessionPins[api.ScopeKey("agy-1", "sess-pin-3")] = true
		s.Messages[api.ScopeKey("agy-1", "sess-run-1")] = []api.Message{
			{ID: "m1", SessionID: "sess-run-1", AgentID: "agy-1", Role: "user", Kind: "message", Text: "启动多会话监控构建"},
			{ID: "m2", SessionID: "sess-run-1", AgentID: "agy-1", Role: "assistant", Kind: "message", Text: "正在执行并行编译与单测"},
		}
		s.Approvals["appr-1"] = api.Approval{
			ID:        "appr-1",
			AgentID:   "codex-1",
			SessionID: "sess-wait-2",
			Title:     "执行部署脚本",
			State:     "pending",
		}
	})
}

// 2. Monitor interactive actions: Multi-Session Matrix cards, lazy messages, layout toggle, picker,
// and switching to Swarm Telemetry / SOS Resolve + Open Session callback.
func TestMonitorActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	var openedAgent, openedSess string
	st := state.NewStore()
	seedMonitorTestStore(st)
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			openedAgent, openedSess = agentID, sessionID
		},
	})
	page.SetTab(state.OpsTabMonitor)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1800)

	// 1. Default tab is 多会话矩阵: auto-populates 6 slots, hides ephemeral, shows live messages & lazy fetch
	waitUntil(t, tt, "matrix cards and lazy messages loaded", func() bool {
		return tt.HasText("多会话矩阵") &&
			tt.HasText("6 个会话") &&
			tt.HasText("矩阵活跃任务 A") &&
			tt.HasText("等待审批部署 B") &&
			tt.HasText("1 待审批") &&
			tt.HasText("正在执行并行编译与单测") &&
			tt.HasText("已完成 sess-wait-2 实时健康检查")
	})
	if tt.HasText("隐藏伴星会话") {
		t.Fatalf("ephemeral session must NOT be shown in Multi-Session Matrix")
	}

	// Open session from first Matrix card
	if err := tt.Click("打开会话"); err != nil {
		t.Fatalf("click matrix 打开会话: %v", err)
	}
	if openedAgent != "agy-1" || openedSess != "sess-run-1" {
		t.Fatalf("matrix OnOpenSession = (%q, %q), want (agy-1, sess-run-1)", openedAgent, openedSess)
	}

	// Layout toggle (3 列 -> 单列聚焦 -> 2 列)
	for _, label := range []string{"3 列", "单列聚焦", "2 列"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click layout %s: %v", label, err)
		}
		tt.Frame()
	}

	// Remove a card (×) -> count drops cleanly from 6 to 5 (manual slot management), then add from "+ 加入会话" picker
	if err := tt.Click("移出"); err != nil {
		t.Fatalf("click 移出: %v", err)
	}
	tt.Frame()
	if tt.HasText("矩阵活跃任务 A") || !tt.HasText("5 个会话") {
		t.Fatalf("expected removed session 矩阵活跃任务 A to disappear and slot count drop to 5; texts=%v", tt.Texts())
	}

	if err := tt.Click("+ 加入会话"); err != nil {
		t.Fatalf("click + 加入会话: %v", err)
	}
	tt.Frame()
	if !tt.HasText("加入会话到监控矩阵") || !tt.HasText("候选扩展会话 G") {
		t.Fatalf("expected session picker drawer with candidate 候选扩展会话 G; texts=%v", tt.Texts())
	}
	if err := tt.Click("加入"); err != nil {
		t.Fatalf("click 加入 in picker: %v", err)
	}
	tt.Frame()
	if !tt.HasText("6 个会话") {
		t.Fatalf("expected 6 slots after adding candidate from picker")
	}

	// 2. Switch to Swarm 遥测与告警 and verify SOS Resolve + Open Session callback
	if err := tt.Click("Swarm 遥测与告警"); err != nil {
		t.Fatalf("click Swarm 遥测与告警: %v", err)
	}
	waitUntil(t, tt, "swarm monitor loaded", func() bool {
		return tt.HasText("GPU 节点响应超时") && tt.HasText("Build Failure Watch")
	})

	if err := tt.Click("打开会话"); err != nil {
		t.Fatalf("click swarm 打开会话: %v", err)
	}
	if openedAgent != "agy-1" || openedSess != "sess-sos-9" {
		t.Fatalf("swarm OnOpenSession = (%q, %q), want (agy-1, sess-sos-9)", openedAgent, openedSess)
	}

	if err := tt.Click("确认处理"); err != nil {
		t.Fatalf("click 确认处理: %v", err)
	}
	waitUntil(t, tt, "sos resolved", func() bool {
		if mock.count("cap:swarm.sos.resolve") != 1 {
			return false
		}
		var hasToast bool
		st.Read(func(s *state.State) {
			for _, toast := range s.Toasts {
				if strings.Contains(toast.Message, "已确认处理 SOS 告警 sos-1") {
					hasToast = true
					break
				}
			}
		})
		return hasToast && tt.HasText("0 待处理")
	})
}

// 3. Accounts interactive actions: Save, Switch, Delete AGY + Switch to Codex platform & SwitchPlatformAccount.
func TestAccountsActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabAccounts)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1800)

	waitUntil(t, tt, "agy accounts & quota loaded", func() bool {
		return tt.HasText("AGY Primary") && tt.HasText("AGY Backup") && tt.HasText("剩余 84%")
	})

	if err := tt.Click("保存当前账号"); err != nil {
		t.Fatalf("click 保存当前账号: %v", err)
	}
	waitUntil(t, tt, "save agy called", func() bool {
		return mock.count("agy:save") >= 1
	})

	if err := tt.Click("切换账号"); err != nil {
		t.Fatalf("click 切换账号: %v", err)
	}
	waitUntil(t, tt, "switch agy called", func() bool {
		return mock.count("agy:switch") >= 1
	})

	if err := tt.Click("导入凭证"); err != nil {
		t.Fatalf("click 导入凭证: %v", err)
	}
	page.accounts.importCredBuf = `{"token":{"access_token":"tok-1"}}`
	tt.Frame()
	if err := tt.Click("确认导入"); err != nil {
		t.Fatalf("click 确认导入: %v", err)
	}
	waitUntil(t, tt, "import agy called", func() bool {
		return mock.count("POST /api/v1/agy-accounts/import") >= 1
	})

	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click 删除: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除账号"); err != nil {
		t.Fatalf("click 确认删除账号: %v", err)
	}
	waitUntil(t, tt, "delete agy called", func() bool {
		return mock.count("agy:delete") >= 1
	})

	// Switch to Codex platform
	if err := tt.Click("Codex"); err != nil {
		t.Fatalf("click Codex: %v", err)
	}
	waitUntil(t, tt, "codex accounts loaded", func() bool {
		return tt.HasText("Codex Main") && tt.HasText("91%")
	})

	if err := tt.Click("保存当前账号"); err != nil {
		t.Fatalf("click codex 保存当前账号: %v", err)
	}
	waitUntil(t, tt, "save codex called", func() bool {
		return mock.count("codex:save") >= 1
	})

	if err := tt.Click("导入凭证"); err != nil {
		t.Fatalf("click codex 导入凭证: %v", err)
	}
	page.accounts.importCredBuf = `{"auth_mode":"apikey","OPENAI_API_KEY":"sk-test"}`
	tt.Frame()
	if !tt.HasText("导入 Codex 账号凭证 (~/.codex/auth.json)") {
		t.Fatalf("expected Codex import drawer header; texts=%v", tt.Texts())
	}
	if err := tt.Click("确认导入"); err != nil {
		t.Fatalf("click codex 确认导入: %v", err)
	}
	waitUntil(t, tt, "import codex called", func() bool {
		return mock.count("POST /api/v1/agent-accounts/codex/import") >= 1
	})

	if err := tt.Click("切换平台账号"); err != nil {
		t.Fatalf("click 切换平台账号: %v", err)
	}
	waitUntil(t, tt, "switch codex called", func() bool {
		return mock.count("codex:switch") >= 1
	})

	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click codex 删除: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除账号"); err != nil {
		t.Fatalf("click codex 确认删除账号: %v", err)
	}
	waitUntil(t, tt, "delete codex called", func() bool {
		return mock.count("codex:delete") >= 1
	})
}

// 4. Analytics 1:1 parity: DirectTokenUsageView (live camelCase JSON + GPU charts in Light & Dark + filters + session jump)
// and CLI 使用 (AgentUsageView: 716, 98.0%, browser.cdp).
func TestAnalyticsActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			var openedAgent, openedSess string
			st := state.NewStore()
			st.SetDark(dark)
			client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
			page := NewPage(st, client, Callbacks{
				OnOpenSession: func(agentID, sessionID string) {
					openedAgent, openedSess = agentID, sessionID
				},
			})
			page.SetTab(state.OpsTabAnalytics)

			tt := newOpsTester(t, func() {
				c := ui.Current()
				c.SetTheme(theme.UITheme(dark))
				page.View()
			}, 1360, 2200)

			// Tab 1: 会话 Token (DirectTokenUsageView) parses exact live camelCase JSON
			waitUntil(t, tt, "direct session analytics loaded", func() bool {
				return tt.HasText("会话 Token 统计") &&
					tt.HasText("2.72B") &&
					tt.HasText("94.9%") &&
					tt.HasText("9,674") &&
					tt.HasText("75") &&
					tt.HasText("每日消耗趋势") &&
					tt.HasText("模型消耗分布") &&
					tt.HasText("claude-opus-4") &&
					tt.HasText("服务器 / Agent 分布") &&
					tt.HasText("Antigravity Local") &&
					tt.HasText("会话消耗排行") &&
					tt.HasText("MyGo Analytics Parity") &&
					tt.HasText("478.6M") &&
					tt.HasText("12.4K / 478.2M / 380.0K")
			})

			// Verify GPU-drawn DailyTrendChart canvas bounds and RingGauge exist and render cleanly
			if chartRect, ok := tt.Find("每日消耗趋势柱状图"); !ok || chartRect.W <= 0 || chartRect.H < 180 {
				t.Fatalf("expected GPU DailyTrendChart rect (H>=180), got ok=%v rect=%+v", ok, chartRect)
			}
			if img := tt.Image(); img == nil || img.Bounds().Empty() {
				t.Fatalf("expected non-empty rendered RGBA frame for GPU charts")
			}

			// Click top session row to navigate via OnOpenSession
			if err := tt.Click("MyGo Analytics Parity"); err != nil {
				t.Fatalf("click ranked session row: %v", err)
			}
			if openedAgent != "agy-local" || openedSess != "sess-top-1" {
				t.Fatalf("ranked session OnOpenSession = (%q, %q), want (agy-local, sess-top-1)", openedAgent, openedSess)
			}

			// Switch time filter to 今日 -> triggers single-day stacked trend + legend
			if err := tt.Click("今日"); err != nil {
				t.Fatalf("click 今日: %v", err)
			}
			waitUntil(t, tt, "today single-day stacked trend", func() bool {
				return mock.count("analytics:sessions:today:all:all") >= 1 &&
					tt.HasText("共 1 天有活跃记录") &&
					tt.HasText("2026-12-28")
			})

			// Filter by server chip (GPU 服务器), then reset to 全部服务器
			if err := tt.Click("GPU 服务器"); err != nil {
				t.Fatalf("click GPU 服务器: %v", err)
			}
			waitUntil(t, tt, "server filter applied", func() bool {
				return mock.count("analytics:sessions:today:all:ssh-gpu-1") >= 1
			})

			// Filter by Agent surface (Codex)
			if err := tt.Click("Codex"); err != nil {
				t.Fatalf("click Codex surface: %v", err)
			}
			waitUntil(t, tt, "surface filter applied", func() bool {
				return mock.count("analytics:sessions:today:codex:ssh-gpu-1") >= 1
			})

			// Tab 2: Switch to CLI 使用 (AgentUsageView)
			if err := tt.Click("CLI 使用"); err != nil {
				t.Fatalf("click CLI 使用: %v", err)
			}
			waitUntil(t, tt, "agent usage view loaded", func() bool {
				return tt.HasText("星序 CLI 使用统计") &&
					tt.HasText("716") &&
					tt.HasText("98.0%") &&
					tt.HasText("browser.cdp") &&
					tt.HasText("Antigravity CLI") &&
					tt.HasText("未识别") &&
					tt.HasText("142 ms") &&
					tt.HasText("1.9 s")
			})
			if img := tt.Image(); img == nil || img.Bounds().Empty() {
				t.Fatalf("expected non-empty rendered RGBA frame for CLI Usage RingGauge")
			}

			// Switch CLI range to 近 24 小时
			if err := tt.Click("近 24 小时"); err != nil {
				t.Fatalf("click 近 24 小时: %v", err)
			}
			waitUntil(t, tt, "agent usage 24h loaded", func() bool {
				return mock.count("agent-usage:24h") >= 1
			})
		})
	}
}

func TestAnalyticsFormattersAndMatrixMessageWindow(t *testing.T) {
	if got := formatTokens(2720000000); got != "2.72B" {
		t.Fatalf("formatTokens(2.72B) = %q", got)
	}
	if got := formatTokens(478600000); got != "478.6M" {
		t.Fatalf("formatTokens(478.6M) = %q", got)
	}
	if got := formatTokens(12400); got != "12.4K" {
		t.Fatalf("formatTokens(12.4K) = %q", got)
	}
	if got := formatTokens(850); got != "850" {
		t.Fatalf("formatTokens(850) = %q", got)
	}
	if got := formatCommaInt(9674); got != "9,674" {
		t.Fatalf("formatCommaInt(9674) = %q", got)
	}
	if got := formatCommaInt(75); got != "75" {
		t.Fatalf("formatCommaInt(75) = %q", got)
	}
	if got := shortDateLabel("2026-12-28"); got != "12-28" {
		t.Fatalf("shortDateLabel = %q", got)
	}

	msgs := []api.Message{
		{ID: "1", Role: "user", Kind: "message", Text: "msg 1"},
		{ID: "2", Role: "assistant", Kind: "message", Text: "msg 2"},
		{ID: "3", Role: "user", Kind: "message", Text: "msg 3"},
		{ID: "4", Role: "assistant", Kind: "message", Text: "msg 4"},
		{ID: "5", Role: "assistant", Kind: "message", Text: ""},
		{ID: "6", Role: "assistant", Kind: "message", Text: "msg 5"},
	}
	latest := latestMatrixMessages(msgs, 3)
	if len(latest) != 3 || latest[0].ID != "3" || latest[1].ID != "4" || latest[2].ID != "6" {
		t.Fatalf("latestMatrixMessages = %+v, want IDs [3, 4, 6]", latest)
	}
}

// 5. Digest interactive actions: Collect, Generate, Markdown Render, Save History, Delete History.
func TestDigestActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabDigest)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1600)

	waitUntil(t, tt, "digest loaded", func() bool {
		return tt.HasText("高管周报模板") && tt.HasText("上周研发汇总")
	})

	if err := tt.Click("一键采集素材"); err != nil {
		t.Fatalf("click 一键采集素材: %v", err)
	}
	waitUntil(t, tt, "digest collected", func() bool {
		return mock.count("POST /api/v1/digest/collect") == 1 && tt.HasText("已采集 2 条素材")
	})

	if err := tt.Click("生成简报"); err != nil {
		t.Fatalf("click 生成简报: %v", err)
	}
	waitUntil(t, tt, "digest generated", func() bool {
		return mock.count("POST /api/v1/digest/generate") == 1 && tt.HasText("今日重点交付")
	})

	if err := tt.Click("归档到历史"); err != nil {
		t.Fatalf("click 归档到历史: %v", err)
	}
	waitUntil(t, tt, "digest saved", func() bool {
		return mock.count("POST /api/v1/digest/history") == 1
	})

	if err := tt.Click("删除简报"); err != nil {
		t.Fatalf("click 删除简报: %v", err)
	}
	waitUntil(t, tt, "digest deleted", func() bool {
		return mock.count("DELETE /api/v1/digest/history") == 1
	})
}

// 6. Learning Radar interactive actions: Trigger Scan, Start Study Session (+ callback), Submit Review.
func TestLearningActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	var studyAgent, studySess string
	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			studyAgent, studySess = agentID, sessionID
		},
	})
	page.SetTab(state.OpsTabLearning)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1800)

	waitUntil(t, tt, "learning loaded", func() bool {
		return tt.HasText("MyGo Immediate-Mode Layout") && tt.HasText("架构导师")
	})

	if err := tt.Click("触发雷达扫描"); err != nil {
		t.Fatalf("click 触发雷达扫描: %v", err)
	}
	waitUntil(t, tt, "learning scan triggered", func() bool {
		return mock.count("POST /api/v1/learning/scans") == 1
	})

	if err := tt.Click("启动学习会话"); err != nil {
		t.Fatalf("click 启动学习会话: %v", err)
	}
	waitUntil(t, tt, "study session started", func() bool {
		return mock.count("POST /api/v1/learning/topics/lt-1/study") == 1 && studyAgent == "agy-1" && studySess == "study-sess-42"
	})

	if err := tt.Click("复习通过"); err != nil {
		t.Fatalf("click 复习通过: %v", err)
	}
	waitUntil(t, tt, "review submitted", func() bool {
		return mock.count("POST /api/v1/learning/topics/lt-1/review") == 1
	})
}

// 7. Backups interactive actions: Create Job, Run Immediate Backup, Restore Version, Delete Job.
func TestBackupsActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabBackups)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(true))
		page.View()
	}, 1360, 1800)

	waitUntil(t, tt, "backups loaded", func() bool {
		return tt.HasText("Nightly Workspace Backup") && tt.HasText("v1-nightly")
	})

	if err := tt.Click("立即备份"); err != nil {
		t.Fatalf("click 立即备份: %v", err)
	}
	waitUntil(t, tt, "backup run done", func() bool {
		return mock.count("POST /api/v1/backups/jobs/bj-1/run") == 1 && tt.HasText("v2-manual")
	})

	if err := tt.Click("一键恢复"); err != nil {
		t.Fatalf("click 一键恢复: %v", err)
	}
	waitUntil(t, tt, "backup restore preview loaded", func() bool {
		return tt.HasText("确认执行恢复") && tt.HasText("/repo/data")
	})
	if err := tt.Click("确认执行恢复"); err != nil {
		t.Fatalf("click 确认执行恢复: %v", err)
	}
	waitUntil(t, tt, "backup restore done", func() bool {
		return mock.count("backup:restore") == 1
	})

	if err := tt.Click("新建备份任务"); err != nil {
		t.Fatalf("click 新建备份任务: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认创建任务"); err != nil {
		t.Fatalf("click 确认创建任务: %v", err)
	}
	waitUntil(t, tt, "backup job created", func() bool {
		return mock.count("POST /api/v1/backups/jobs") == 1
	})

	if err := tt.Click("删除任务"); err != nil {
		t.Fatalf("click 删除任务: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除任务"); err != nil {
		t.Fatalf("click 确认删除任务: %v", err)
	}
	waitUntil(t, tt, "backup job deleted", func() bool {
		return mock.count("backup:delete") == 1
	})
}

// 13. Nav rail click switching, live badge updates, and nil-client resilience.
func TestNavRailClickSwitchingAndLiveBadges(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	st.Navigate(state.RouteOps, state.OpsTabMonitor)
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1200)

	waitUntil(t, tt, "badges prefetched", func() bool {
		page.mu.RLock()
		ok := page.badgesLoaded && page.badgeSOS == 1 && page.badgeBastion == 1 && page.badgeSentinel == 1
		page.mu.RUnlock()
		return ok && tt.HasText("统一监控")
	})

	// Click left rail items directly and verify activeTab + Store sub-tab sync
	navClicks := []struct {
		label string
		tab   string
		text  string
	}{
		{"账号与配额", state.OpsTabAccounts, "AGY Primary"},
		{"堡垒机 SSH", state.OpsTabBastion, "prod-k8s-master"},
		{"网页哨兵", state.OpsTabWebSentinel, "Q1 算力扩容预算申请"},
		{"DBX 查询", state.OpsTabDBX, "Analytics PG"},
	}
	for _, nc := range navClicks {
		if err := tt.Click(nc.label); err != nil {
			t.Fatalf("click rail %q: %v", nc.label, err)
		}
		if page.ActiveTab() != nc.tab {
			t.Fatalf("after clicking %q: ActiveTab = %q, want %q", nc.label, page.ActiveTab(), nc.tab)
		}
		_, sub := st.CurrentRoute()
		if sub != nc.tab {
			t.Fatalf("after clicking %q: store subTab = %q, want %q", nc.label, sub, nc.tab)
		}
		waitUntil(t, tt, "rail switch to "+nc.tab, func() bool {
			return tt.HasText(nc.text)
		})
	}

	// Nil-client zero-panic smoke test across all 11 tabs
	t.Run("nil_client_offline", func(t *testing.T) {
		offlinePage := NewPage(nil, nil, Callbacks{})
		ttOffline := newOpsTester(t, func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(true))
			offlinePage.View()
		}, 1200, 900)
		for _, it := range opsNavItems {
			offlinePage.SetTab(it.ID)
			ttOffline.Frame()
			if !ttOffline.HasText(it.Title) {
				t.Fatalf("offline tab %q missing title %q", it.ID, it.Title)
			}
		}
	})
}

// 8. Bastion SSH interactive actions: Tail, Exec Command, Ctrl+C, Approvals Decide, Audit, Save Config.
func TestBastionActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabBastion)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(true))
		page.View()
	}, 1360, 1600)

	waitUntil(t, tt, "bastion terminal loaded", func() bool {
		return tt.HasText("prod-k8s-master") && tt.HasText("up 45 days")
	})

	if tt.HasText("执行命令") || tt.HasText("输入 SSH 命令") {
		t.Fatalf("expected removed bottom SSH command input bar not to render")
	}
	if err := tt.Click("刷新输出"); err != nil {
		t.Fatalf("click 刷新输出: %v", err)
	}
	waitUntil(t, tt, "bastion tail refreshed", func() bool {
		return mock.count("GET /api/v1/ext/bastion-ssh/sessions/bs-1/tail") >= 2
	})

	if err := tt.Click("Ctrl+C"); err != nil {
		t.Fatalf("click Ctrl+C: %v", err)
	}
	waitUntil(t, tt, "bastion interrupt", func() bool {
		return mock.count("POST /api/v1/ext/bastion-ssh/sessions/bs-1/interrupt") == 1
	})

	// Switch to Approvals sub-tab and Approve
	if err := tt.Click("审批待办 (1)"); err != nil {
		t.Fatalf("click 审批待办: %v", err)
	}
	waitUntil(t, tt, "bastion approvals visible", func() bool {
		return tt.HasText("systemctl restart nginx")
	})
	if err := tt.Click("批准执行"); err != nil {
		t.Fatalf("click 批准执行: %v", err)
	}
	waitUntil(t, tt, "bastion approval decided", func() bool {
		return mock.count("POST /api/v1/ext/bastion-ssh/approvals/ap-1/decide") == 1
	})

	// Switch to Audit & Config sub-tabs
	if err := tt.Click("审计日志 (1)"); err != nil {
		t.Fatalf("click 审计日志: %v", err)
	}
	tt.Frame()
	if !tt.HasText("df -h") {
		t.Fatalf("expected audit entry df -h")
	}

	if err := tt.Click("安全配置"); err != nil {
		t.Fatalf("click 安全配置: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存堡垒机配置"); err != nil {
		t.Fatalf("click 保存堡垒机配置: %v", err)
	}
	waitUntil(t, tt, "bastion config saved", func() bool {
		return mock.count("PUT /api/v1/ext/bastion-ssh/config") == 1
	})
}

// 9. Colab GPU interactive actions: Probe GPU, Create Job, Cancel Job, Unassign Runtime, Unassign All.
func TestColabActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabColab)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1800)

	waitUntil(t, tt, "colab loaded", func() bool {
		return tt.HasText("NVIDIA A100-SXM4") && tt.HasText("142.5 CU") && tt.HasText("LoRA Finetune")
	})

	if err := tt.Click("探活 GPU"); err != nil {
		t.Fatalf("click 探活 GPU: %v", err)
	}
	waitUntil(t, tt, "colab probed", func() bool {
		return mock.count("POST /api/v1/ext/colab-compute/runtimes/ep-a100-1/probe") == 1 && tt.HasText("92%")
	})

	if err := tt.Click("创建算力任务"); err != nil {
		t.Fatalf("click 创建算力任务: %v", err)
	}
	tt.Frame()
	if err := tt.Click("提交算力任务"); err != nil {
		t.Fatalf("click 提交算力任务: %v", err)
	}
	waitUntil(t, tt, "colab job created", func() bool {
		return mock.count("POST /api/v1/ext/colab-compute/jobs") == 1 && tt.HasText("Eval Run")
	})

	if err := tt.Click("取消任务"); err != nil {
		t.Fatalf("click 取消任务: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认取消任务"); err != nil {
		t.Fatalf("click 确认取消任务: %v", err)
	}
	waitUntil(t, tt, "colab job canceled", func() bool {
		return mock.count("colab:cancel") == 1
	})

	if err := tt.Click("释放运行时"); err != nil {
		t.Fatalf("click 释放运行时: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认释放运行时"); err != nil {
		t.Fatalf("click 确认释放运行时: %v", err)
	}
	waitUntil(t, tt, "colab single runtime unassigned", func() bool {
		return mock.count("POST /api/v1/ext/colab-compute/runtimes/ep-a100-1/unassign") == 1
	})

	// Refresh cloud state to bring runtime back and test Unassign All
	if err := tt.Click("同步云端状态"); err != nil {
		t.Fatalf("click 同步云端状态: %v", err)
	}
	waitUntil(t, tt, "colab refreshed", func() bool {
		return mock.count("POST /api/v1/ext/colab-compute/refresh") == 1 && tt.HasText("释放全部运行时")
	})

	if err := tt.Click("释放全部运行时"); err != nil {
		t.Fatalf("click 释放全部运行时: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认释放全部"); err != nil {
		t.Fatalf("click 确认释放全部: %v", err)
	}
	waitUntil(t, tt, "colab all unassigned", func() bool {
		return mock.count("POST /api/v1/ext/colab-compute/runtimes/unassign-all") == 1
	})
}

// 10. GitLab CI interactive actions: Job Trace Monospace Viewer, Retry/Cancel Pipeline, Retry Job.
func TestGitLabActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabGitLab)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(true))
		page.View()
	}, 1360, 1800)

	waitUntil(t, tt, "gitlab loaded", func() bool {
		return tt.HasText("Corp GitLab") && tt.HasText("go-test-race")
	})

	if err := tt.Click("查看日志"); err != nil {
		t.Fatalf("click 查看日志: %v", err)
	}
	waitUntil(t, tt, "gitlab job trace loaded", func() bool {
		return mock.count("GET /api/v1/gitlab/jobs/201/trace") == 1 && tt.HasText("expected 200 got 500")
	})

	if err := tt.Click("重试流水线"); err != nil {
		t.Fatalf("click 重试流水线: %v", err)
	}
	waitUntil(t, tt, "gitlab pipeline retried", func() bool {
		page.mu.Lock()
		busy := page.gitlab.busy
		page.mu.Unlock()
		return mock.count("POST /api/v1/gitlab/pipelines/101/retry") == 1 && !busy && page.localRev().Peek() >= page.localRev().Version()
	})
	tt.Frame()

	if err := tt.Click("重试 Job"); err != nil {
		t.Fatalf("click 重试 Job: %v", err)
	}
	waitUntil(t, tt, "gitlab job retried", func() bool {
		return mock.count("POST /api/v1/gitlab/jobs/201/retry") == 1
	})

	// Switch to active running pipeline #102 to exercise Cancel action (matches 1:1 GitLabCIViewer.tsx)
	if err := tt.Click("#102"); err != nil {
		t.Fatalf("click #102: %v", err)
	}
	waitUntil(t, tt, "gitlab pipeline #102 detail loaded", func() bool {
		return tt.HasText("build-app") && tt.HasText("取消")
	})
	if err := tt.Click("取消流水线"); err != nil {
		t.Fatalf("click 取消流水线: %v", err)
	}
	waitUntil(t, tt, "gitlab pipeline #102 canceled", func() bool {
		return mock.count("POST /api/v1/gitlab/pipelines/102/cancel") == 1
	})
}

// 11. Web Sentinel interactive actions: Approve OA, Ensure Token, Download Extension URL, Clear Events, Delete Series.
func TestSentinelActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	var openedTitle, openedURL string
	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{
		OnOpenWebViewer: func(title, url string) {
			openedTitle, openedURL = title, url
		},
	})
	page.SetTab(state.OpsTabWebSentinel)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 2000)

	waitUntil(t, tt, "sentinel loaded", func() bool {
		return tt.HasText("Q1 算力扩容预算申请") && tt.HasText("OA 预算审批监控") && tt.HasText("RTX 5090 工作站卡")
	})

	if err := tt.Click("批准 OA"); err != nil {
		t.Fatalf("click 批准 OA: %v", err)
	}
	waitUntil(t, tt, "sentinel OA acted", func() bool {
		return mock.count("POST /api/v1/noosphere/preflight/oa-1/act") == 1
	})

	if err := tt.Click("生成配对令牌"); err != nil {
		t.Fatalf("click 生成配对令牌: %v", err)
	}
	waitUntil(t, tt, "sentinel token ensured", func() bool {
		return mock.count("POST /api/v1/ext/web-sentinel/token/ensure") == 1
	})

	if err := tt.Click("下载浏览器扩展"); err != nil {
		t.Fatalf("click 下载浏览器扩展: %v", err)
	}
	if !strings.HasSuffix(openedURL, "/api/v1/ext/web-sentinel/extension.zip") || openedTitle == "" {
		t.Fatalf("OnOpenWebViewer = (%q, %q), expected extension.zip", openedTitle, openedURL)
	}

	if err := tt.Click("清空事件"); err != nil {
		t.Fatalf("click 清空事件: %v", err)
	}
	waitUntil(t, tt, "sentinel events cleared", func() bool {
		return mock.count("DELETE /api/v1/ext/web-sentinel/events") == 1
	})

	if err := tt.Click("移除追踪"); err != nil {
		t.Fatalf("click 移除追踪: %v", err)
	}
	waitUntil(t, tt, "sentinel series deleted", func() bool {
		return mock.count("DELETE /api/v1/ext/web-sentinel/series/sku-rtx5090") == 1
	})
}

// 12. DBX interactive actions: Exec SQL, Result Table Render, Cancel Query, Open Web Viewer.
func TestDBXActions(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	var openedTitle, openedURL string
	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{
		OnOpenWebViewer: func(title, url string) {
			openedTitle, openedURL = title, url
		},
	})
	page.SetTab(state.OpsTabDBX)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1800)

	waitUntil(t, tt, "dbx loaded", func() bool {
		return tt.HasText("Analytics PG (postgres)") && tt.HasText("metrics") && tt.HasText("astrorder-core")
	})

	if err := tt.Click("执行 SQL"); err != nil {
		t.Fatalf("click 执行 SQL: %v", err)
	}
	waitUntil(t, tt, "dbx query result table rendered", func() bool {
		return mock.count("POST /api/v1/plugins/dbx-exec/query") == 1 && tt.HasText("gateway") && tt.HasText("1280")
	})

	if err := tt.Click("取消查询"); err != nil {
		t.Fatalf("click 取消查询: %v", err)
	}
	waitUntil(t, tt, "dbx cancel called", func() bool {
		return mock.count("POST /api/v1/plugins/dbx-exec/cancel") == 1
	})

	if err := tt.Click("打开 DBX Web Viewer"); err != nil {
		t.Fatalf("click 打开 DBX Web Viewer: %v", err)
	}
	if !strings.HasSuffix(openedURL, "/api/v1/plugins/dbx/") || openedTitle != "DBX Web Viewer" {
		t.Fatalf("OnOpenWebViewer = (%q, %q), expected DBX Web Viewer URL", openedTitle, openedURL)
	}
}

// 14. ViewSingleTab renders ONLY the active workspace full-width WITHOUT the 196px inner left sub-rail.
func TestOpsViewSingleTabNoInnerRail(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	tabs := []struct {
		tab        string
		expectText string
	}{
		{state.OpsTabMonitor, "多会话矩阵"},
		{state.OpsTabAccounts, "AGY Primary"},
		{state.OpsTabAnalytics, "2.72B"},
		{state.OpsTabDigest, "上周研发汇总"},
		{state.OpsTabLearning, "MyGo Immediate-Mode Layout"},
		{state.OpsTabBackups, "Nightly Workspace Backup"},
	}

	for _, dark := range []bool{false, true} {
		modeName := "light"
		if dark {
			modeName = "dark"
		}
		t.Run(modeName, func(t *testing.T) {
			st := state.NewStore()
			st.SetDark(dark)
			seedMonitorTestStore(st)
			client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
			page := NewPage(st, client, Callbacks{})

			curTab := ui.NewSignal(state.OpsTabMonitor)
			tt := newOpsTester(t, func() {
				c := ui.Current()
				c.SetTheme(theme.UITheme(dark))
				ui.Dynamic(func() {
					page.ViewSingleTab(curTab.Get())
				})
			}, 1360, 1200)

			for _, tc := range tabs {
				curTab.Set(tc.tab)
				waitUntil(t, tt, "single tab "+tc.tab, func() bool {
					return tt.HasText(tc.expectText)
				})
				if tt.HasText("运维与插件") || tt.HasText("运营治理") || tt.HasText("开发者插件") {
					t.Fatalf("ViewSingleTab(%q) must NOT render the redundant 196px inner left sub-rail; texts=%v", tc.tab, tt.Texts())
				}
			}
		})
	}
}

// 15. ViewSidecarPanel renders ALL 5 developer plugins cleanly at narrow Sidecar width (440x840 & 360x840)
// with full interactivity, zero panics, and no inner sub-rail.
func TestOpsViewSidecarPanelAll5NarrowWidth(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	panels := []struct {
		panelID    string
		expectText string
	}{
		{"bastion", "prod-k8s-master"},
		{"colab", "NVIDIA A100-SXM4"},
		{"gitlab", "go-test-race"},
		{"sentinel", "Q1 算力扩容预算申请"},
		{"web-sentinel", "Q1 算力扩容预算申请"},
		{"dbx", "Analytics PG (postgres)"},
	}

	for _, width := range []int{440, 360} {
		for _, dark := range []bool{false, true} {
			name := "w440"
			if width == 360 {
				name = "w360"
			}
			if dark {
				name += "_dark"
			} else {
				name += "_light"
			}
			t.Run(name, func(t *testing.T) {
				st := state.NewStore()
				st.SetDark(dark)
				client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
				page := NewPage(st, client, Callbacks{})

				activePanel := ui.NewSignal("bastion")
				tt := newOpsTester(t, func() {
					c := ui.Current()
					c.SetTheme(theme.UITheme(dark))
					ui.Dynamic(func() {
						page.ViewSidecarPanel(activePanel.Get())
					})
				}, width, 840)

				for _, tc := range panels {
					activePanel.Set(tc.panelID)
					waitUntil(t, tt, "sidecar panel "+tc.panelID, func() bool {
						return tt.HasText(tc.expectText)
					})
					if tt.HasText("运维与插件") || tt.HasText("运营治理") {
						t.Fatalf("ViewSidecarPanel(%q) must NOT render Ops inner nav rail; texts=%v", tc.panelID, tt.Texts())
					}
				}

				// Unknown panel ID renders safe fallback without panic
				activePanel.Set("nonexistent-plugin")
				tt.Frame()
				if !tt.HasText("未知的侧边栏插件面板") {
					t.Fatalf("expected fallback empty state for unknown sidecar panel, texts=%v", tt.Texts())
				}
			})
		}
	}

	// Interactive narrow-sidecar verification (440x1600 height so stacked cards are clickable)
	t.Run("interactive_440", func(t *testing.T) {
		st := state.NewStore()
		client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
		page := NewPage(st, client, Callbacks{})

		activePanel := ui.NewSignal("bastion")
		tt := newOpsTester(t, func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			ui.Dynamic(func() {
				page.ViewSidecarPanel(activePanel.Get())
			})
		}, 440, 1600)

		// Bastion: terminal viewport without bottom command bar + switch to approvals + audit + config
		waitUntil(t, tt, "sidecar bastion loaded", func() bool {
			return tt.HasText("prod-k8s-master") && tt.HasText("up 45 days")
		})
		if tt.HasText("执行命令") || tt.HasText("输入 SSH 命令") {
			t.Fatalf("sidecar bastion should not render removed bottom command input bar")
		}
		if err := tt.Click("审批待办 (1)"); err != nil {
			t.Fatalf("sidecar bastion click 审批待办: %v", err)
		}
		waitUntil(t, tt, "sidecar bastion approvals", func() bool {
			return tt.HasText("systemctl restart nginx")
		})
		if err := tt.Click("审计日志 (1)"); err != nil {
			t.Fatalf("sidecar bastion click 审计日志: %v", err)
		}
		tt.Frame()
		if !tt.HasText("df -h") {
			t.Fatalf("sidecar bastion audit missing df -h")
		}

		// Colab: probe GPU
		activePanel.Set("colab")
		waitUntil(t, tt, "sidecar colab loaded", func() bool {
			return tt.HasText("NVIDIA A100-SXM4") && tt.HasText("LoRA Finetune")
		})
		if err := tt.Click("探活 GPU"); err != nil {
			t.Fatalf("sidecar colab click 探活 GPU: %v", err)
		}
		waitUntil(t, tt, "sidecar colab probed", func() bool {
			return tt.HasText("92%")
		})

		// GitLab: view job trace
		activePanel.Set("gitlab")
		waitUntil(t, tt, "sidecar gitlab loaded", func() bool {
			return tt.HasText("go-test-race")
		})
		if err := tt.Click("查看日志"); err != nil {
			t.Fatalf("sidecar gitlab click 查看日志: %v", err)
		}
		waitUntil(t, tt, "sidecar gitlab trace", func() bool {
			return tt.HasText("expected 200 got 500")
		})

		// Web Sentinel: pending OA diff card appears above fold & Approve works
		activePanel.Set("sentinel")
		waitUntil(t, tt, "sidecar sentinel loaded", func() bool {
			return tt.HasText("Q1 算力扩容预算申请") && tt.HasText("批准 OA")
		})
		if err := tt.Click("批准 OA"); err != nil {
			t.Fatalf("sidecar sentinel click 批准 OA: %v", err)
		}
		waitUntil(t, tt, "sidecar sentinel OA acted", func() bool {
			return mock.count("POST /api/v1/noosphere/preflight/oa-1/act") >= 1
		})

		// DBX: exec SQL & render results (plus wide-schema >4 col card rendering check)
		activePanel.Set("dbx")
		waitUntil(t, tt, "sidecar dbx loaded", func() bool {
			return tt.HasText("Analytics PG (postgres)")
		})
		if err := tt.Click("执行 SQL"); err != nil {
			t.Fatalf("sidecar dbx click 执行 SQL: %v", err)
		}
		waitUntil(t, tt, "sidecar dbx result", func() bool {
			return tt.HasText("gateway") && tt.HasText("1280")
		})

		// Exercise compact >4-column stacked record card branch at 440px width
		page.mu.Lock()
		page.dbx.result = &api.DBXQueryResult{
			OK:             true,
			TotalElapsedMs: 9,
			Results: []api.DBXStatementResult{
				{
					RowCount: 1,
					Columns: []api.DBXColumnMeta{
						{Name: "id"}, {Name: "host"}, {Name: "region"}, {Name: "status"}, {Name: "latency_ms"},
					},
					Rows: [][]any{{"n-1", "edge-01", "ap-east", "healthy", float64(12)}},
				},
			},
		}
		page.mu.Unlock()
		page.notify()
		tt.Frame()
		if !tt.HasText("edge-01") || !tt.HasText("latency_ms:") {
			t.Fatalf("expected compact stacked record cards for >4 DBX columns, texts=%v", tt.Texts())
		}
	})
}

// 16. PendingCounts prefetches and returns live badge counts for Right Sidecar launcher icons.
func TestOpsPendingCounts(t *testing.T) {
	mock := newMockOpsServer()
	defer mock.close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	page := NewPage(st, client, Callbacks{})

	// First call triggers async prefetch without blocking
	_, _, _ = page.PendingCounts()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sos, bst, sen := page.PendingCounts()
		if sos == 1 && bst == 1 && sen == 1 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	sos, bst, sen := page.PendingCounts()
	t.Fatalf("PendingCounts() = (%d, %d, %d), want (1, 1, 1)", sos, bst, sen)
}

// 17. Accounts 1:1 parity: per-account AgyQuotaTiles, reset countdowns, AgyQuotaSummary, Refresh Settings, and Hermes placeholder.
func TestAccountsQuotaTilesAndRefreshSettings(t *testing.T) {
	futureReset := time.Now().Add(3*time.Hour + 25*time.Minute).Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/agy-accounts/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AccountTarget{{ID: "local", Name: "Local Host"}, {ID: "ssh-dev", Name: "Dev Server"}},
			})
		case "/api/v1/agy-accounts":
			if id := r.URL.Query().Get("account_id"); id != "" {
				frac := 0.88
				if id == "acc-2" {
					frac = 0.34
				}
				_ = json.NewEncoder(w).Encode(api.AgyQuota{
					Plan:   "Ultra",
					TierID: "tier-ultra",
					AsOf:   "2026-12-28T09:15:00Z",
					Groups: []api.AgyQuotaGroup{
						{
							Name: "Gemini 3 Pro",
							Buckets: []api.AgyQuotaBucket{
								{ID: "g3-5h", Name: "5h Window", Window: "5h", RemainingFraction: frac, ResetAt: futureReset},
							},
						},
						{
							Name: "Claude Opus 4",
							Buckets: []api.AgyQuotaBucket{
								{ID: "c4-7d", Name: "Weekly", Window: "7d", RemainingFraction: 0.62, ResetAt: futureReset},
							},
						},
					},
				})
				return
			}
			if r.URL.Query().Get("environment_id") != "" {
				_ = json.NewEncoder(w).Encode(api.AgyAccountState{
					CurrentAccountID:       "acc-1",
					QuotaSupported:         true,
					IsolatedQuotaSupported: true,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgyAccount{
					{ID: "acc-1", Name: "Work Ultra", Email: "work@astrorder.dev", AuthMode: "oauth", Current: true},
					{ID: "acc-2", Name: "Backup Pro", Email: "backup@astrorder.dev", AuthMode: "oauth", Current: false},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})
	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.ViewDirect(state.OpsTabAccounts)
	}, 1440, 1200)

	waitUntil(t, tt, "per-account quota tiles and reset countdowns", func() bool {
		return tt.HasText("Agent 账号管理") &&
			tt.HasText("Work Ultra") &&
			tt.HasText("Backup Pro") &&
			tt.HasText("剩余 88%") &&
			tt.HasText("剩余 34%") &&
			tt.HasText("后重置") &&
			tt.HasText("当前活跃账号")
	})

	// Open Refresh Settings and change interval
	if err := tt.Click("刷新设置"); err != nil {
		t.Fatalf("click 刷新设置: %v", err)
	}
	tt.Frame()
	if !tt.HasText("自动刷新配额设置") || !tt.HasText("当前账号刷新间隔:") {
		t.Fatalf("expected AccountRefreshSettings panel; texts=%v", tt.Texts())
	}
	if err := tt.Click("15 分钟"); err != nil {
		t.Fatalf("click 15 分钟: %v", err)
	}
	tt.Frame()
	if page.accounts.refreshCurrentMin != 15 {
		t.Fatalf("expected refreshCurrentMin=15, got %d", page.accounts.refreshCurrentMin)
	}

	// Hermes coming-soon platform item renders gracefully
	if err := tt.Click("Hermes"); err != nil {
		t.Fatalf("click Hermes: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Hermes 账号管理尚未接入") {
		t.Fatalf("expected Hermes placeholder; texts=%v", tt.Texts())
	}
}

// 18. Web Sentinel OA Approval Form Dropdowns: required validation + ui.SelectBase selection + FormValues submission.
func TestSentinelOAFormDropdownsAndValidation(t *testing.T) {
	var (
		mu         sync.Mutex
		actPayload api.NoospherePreFlightActRequest
		actCount   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/ext/web-sentinel/overview":
			_ = json.NewEncoder(w).Encode(api.WebSentinelOverview{
				PluginEnabled:     true,
				TokenConfigured:   true,
				TokenPreview:      "ws-tok-***",
				ExtensionZipReady: true,
				ExtensionOnline:   true,
				ExtensionTabs:     []api.WebSentinelTab{{TabID: 7, Title: "OA 审批流", URL: "https://oa.corp.local/flow/88", Active: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":             "oa-form-1",
						"source":         "oa_sentinel",
						"connector_name": "企业 OA",
						"autonomy_level": "L2",
						"status":         "pending",
						"title":          "核心集群 H100 节点采购审批",
						"summary":        "需确认审批意见并选择预算归属成本中心后放行",
						"detail_fields":  map[string]string{"申请单号": "OA-2026-0891", "金额": "¥128,000"},
						"detail_body":    "- 原月度配额: 4x A100\n+ 新月度配额: 4x A100 + 2x H100",
						"recommendation": "建议选择同意立项并归属 AI 实验室预算",
						"form_fields": []map[string]any{
							{
								"key":      "decision",
								"label":    "审批结论",
								"kind":     "select",
								"options":  []string{"同意立项", "退回修改", "转交架构师"},
								"required": true,
							},
							{
								"key":      "cost_center",
								"label":    "预算归属部门",
								"kind":     "select",
								"options":  []string{"核心平台部", "基础设施组", "AI 实验室"},
								"required": true,
							},
						},
						"draft_form_values": map[string]string{
							"decision": "同意立项",
						},
						"created_at": "2026-12-28T09:10:00Z",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/preflight/oa-form-1/act":
			var body api.NoospherePreFlightActRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			actPayload = body
			actCount++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":   true,
				"pack": api.NoospherePreFlightPack{ID: "oa-form-1", Status: "approved"},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})
	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.ViewDirect(state.OpsTabWebSentinel)
	}, 1440, 1200)

	waitUntil(t, tt, "sentinel OA form dropdowns hydrated", func() bool {
		return tt.HasText("核心集群 H100 节点采购审批") &&
			tt.HasText("审批表单字段") &&
			tt.HasText("审批结论 *") &&
			tt.HasText("识海预选") &&
			tt.HasText("同意立项") &&
			tt.HasText("预算归属部门 *")
	})

	// Submitting before selecting required cost_center must block and display inline error
	if err := tt.Click("批准 OA"); err != nil {
		t.Fatalf("click 批准 OA (validation test): %v", err)
	}
	tt.Frame()
	if !tt.HasText("请先选择必填字段: 预算归属部门") {
		t.Fatalf("expected required validation error, texts=%v", tt.Texts())
	}
	mu.Lock()
	if actCount != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 act calls when required field missing, got %d", actCount)
	}
	mu.Unlock()

	// Open the native SelectBase dropdown for 预算归属部门 and pick AI 实验室
	if err := tt.Click("请选择 预算归属部门"); err != nil {
		t.Fatalf("click dropdown trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("AI 实验室"); err != nil {
		t.Fatalf("select AI 实验室: %v", err)
	}
	tt.Frame()

	// Now approve submits form_values to /act!
	if err := tt.Click("批准 OA"); err != nil {
		t.Fatalf("click 批准 OA (submit): %v", err)
	}
	waitUntil(t, tt, "OA form_values submitted", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return actCount == 1
	})
	mu.Lock()
	gotDecision := actPayload.FormValues["decision"]
	gotCenter := actPayload.FormValues["cost_center"]
	mu.Unlock()
	if gotDecision != "同意立项" || gotCenter != "AI 实验室" {
		t.Fatalf("submitted FormValues = %v, want decision=同意立项 cost_center=AI 实验室", actPayload.FormValues)
	}
}

// 19. GitLab CI tail-lines switcher (100/200/500行) & Bastion quick-toggle Policy Pill.
func TestGitLabTailSwitcherAndBastionPolicyToggle(t *testing.T) {
	var (
		mu            sync.Mutex
		lastTraceTail string
		lastPolicy    string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/gitlab/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.GitLabInstance{{ID: "gl-1", Name: "Corp GitLab", Host: "gitlab.local", IsDefault: true}},
			})
		case "/api/v1/gitlab/pipelines":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
				Configured: true,
				Matched:    true,
				Pipelines:  []api.GitLabPipelineSummary{{ID: 101, Status: "failed", Ref: "main", ShortSHA: "a1b2c3d", MatchesHead: true, Duration: 124}},
			})
		case "/api/v1/gitlab/pipelines/101":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelineDetailResponse{
				Pipeline: api.GitLabPipelineSummary{ID: 101, Status: "failed", Ref: "main", ShortSHA: "a1b2c3d", Duration: 124},
				Stages: []api.GitLabStageGroup{
					{Name: "test", Status: "failed", Jobs: []api.GitLabJobSummary{{ID: 201, Name: "go-test-race", Stage: "test", Status: "failed", Duration: 65}}},
				},
			})
		case "/api/v1/gitlab/jobs/201/trace":
			mu.Lock()
			lastTraceTail = r.URL.Query().Get("tail")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.GitLabJobTraceResponse{JobID: 201, TailLines: 500, TotalLines: 620, Trace: "tail=" + r.URL.Query().Get("tail")})
		case "/api/v1/ext/bastion-ssh/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true, "policy": "manual"})
		case "/api/v1/ext/bastion-ssh/config":
			var cfg api.BastionConfig
			_ = json.NewDecoder(r.Body).Decode(&cfg)
			mu.Lock()
			lastPolicy = cfg.Policy
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "config": cfg})
		case "/api/v1/ext/bastion-ssh/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{{ID: "bs-1", Title: "prod-k8s-master", Host: "10.0.1.12", Port: 22, Username: "ops", State: "connected"}},
			})
		case "/api/v1/ext/bastion-ssh/sessions/bs-1/tail":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "output": "$ uptime\n up 45 days"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})

	panel := ui.NewSignal("gitlab")
	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		ui.Dynamic(func() {
			page.ViewSidecarPanel(panel.Get())
		})
	}, 520, 1200)

	waitUntil(t, tt, "gitlab sidecar loaded", func() bool {
		return tt.HasText("go-test-race") && tt.HasText("2m 4s") && tt.HasText("HEAD")
	})
	if err := tt.Click("查看日志"); err != nil {
		t.Fatalf("click 查看日志: %v", err)
	}
	waitUntil(t, tt, "initial 200-line trace loaded", func() bool {
		return tt.HasText("tail=200")
	})
	if err := tt.Click("500行"); err != nil {
		t.Fatalf("click 500行: %v", err)
	}
	waitUntil(t, tt, "500-line trace re-fetched", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return lastTraceTail == "500" && tt.HasText("tail=500")
	})

	// Bastion quick-toggle policy pill
	panel.Set("bastion")
	waitUntil(t, tt, "bastion sidecar loaded", func() bool {
		return tt.HasText("prod-k8s-master") && tt.HasText("手动审批")
	})
	if err := tt.Click("切换策略: 手动审批"); err != nil {
		t.Fatalf("click bastion policy toggle: %v", err)
	}
	waitUntil(t, tt, "bastion policy toggled to readonly_auto", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return lastPolicy == "readonly_auto" && tt.HasText("只读自动放行")
	})
}

const opsAuditSnapshotDir = "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"

func saveOpsAuditPNG(t *testing.T, dir, filename string, img image.Image) {
	t.Helper()
	if img == nil || img.Bounds().Empty() {
		t.Fatalf("snapshot %s rendered empty image", filename)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	outPath := filepath.Join(dir, filename)
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", outPath, err)
	}
}

// 20. Visual Audit Snapshots (1440x900) for Track 5 1:1 WebView Polish verification:
//   - audit_accounts.png
//   - audit_colab.png
//   - audit_sentinel.png
//   - audit_bastion_sidecar.png (520px Right Sidecar inside 1440x900 frame)
//   - audit_gitlab_sidecar.png  (520px Right Sidecar inside 1440x900 frame)
func TestOpsVisualAuditSnapshots(t *testing.T) {
	snapDir := strings.TrimSpace(os.Getenv("ASTRORDER_OPS_AUDIT_DIR"))
	if snapDir == "" {
		snapDir = opsAuditSnapshotDir
	}
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		snapDir = t.TempDir()
	}

	reset3h := time.Now().Add(3*time.Hour + 18*time.Minute).Unix()
	reset2d := time.Now().Add(52 * time.Hour).Unix()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		// Rich Accounts Pool
		case "/api/v1/agy-accounts/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AccountTarget{
					{ID: "local", Name: "Local Host (本机)"},
					{ID: "ssh-gpu", Name: "GPU Workhorse"},
				},
			})
		case "/api/v1/agy-accounts":
			if id := r.URL.Query().Get("account_id"); id != "" {
				switch id {
				case "agy-main":
					_ = json.NewEncoder(w).Encode(api.AgyQuota{
						Plan:         "Ultra",
						TierID:       "google-one-ai-ultra",
						AccountLabel: "主力研发账号",
						AsOf:         "2026-12-28T09:42:00Z",
						Groups: []api.AgyQuotaGroup{
							{Name: "Gemini 3 Pro", Buckets: []api.AgyQuotaBucket{
								{ID: "g3p-5h", Name: "5h Window", Window: "5h", RemainingFraction: 0.86, ResetAt: reset3h},
								{ID: "g3p-7d", Name: "Weekly", Window: "7d", RemainingFraction: 0.72, ResetAt: reset2d},
							}},
							{Name: "Claude Opus 4", Buckets: []api.AgyQuotaBucket{
								{ID: "co4-5h", Name: "5h Window", Window: "5h", RemainingFraction: 0.64, ResetAt: reset3h},
								{ID: "co4-7d", Name: "Weekly", Window: "7d", RemainingFraction: 0.58, ResetAt: reset2d},
							}},
						},
					})
				case "agy-backup":
					_ = json.NewEncoder(w).Encode(api.AgyQuota{
						Plan:   "Pro",
						TierID: "tier-pro",
						AsOf:   "2026-12-28T09:40:00Z",
						Groups: []api.AgyQuotaGroup{
							{Name: "Gemini 3 Pro", Buckets: []api.AgyQuotaBucket{
								{ID: "g3p-5h", Name: "5h Window", Window: "5h", RemainingFraction: 0.42, ResetAt: reset3h},
							}},
							{Name: "Claude Opus 4", Buckets: []api.AgyQuotaBucket{
								{ID: "co4-5h", Name: "5h Window", Window: "5h", RemainingFraction: 0.16, ResetAt: reset3h},
							}},
						},
					})
				default:
					_ = json.NewEncoder(w).Encode(api.AgyQuota{
						Plan:   "Team",
						TierID: "workspace-team",
						AsOf:   "2026-12-28T09:38:00Z",
						Groups: []api.AgyQuotaGroup{
							{Name: "Gemini 3 Pro", Buckets: []api.AgyQuotaBucket{
								{ID: "g3p-5h", Name: "5h Window", Window: "5h", RemainingFraction: 0.96, ResetAt: reset3h},
							}},
							{Name: "Claude Opus 4", Buckets: []api.AgyQuotaBucket{
								{ID: "co4-5h", Name: "5h Window", Window: "5h", RemainingFraction: 0.91, ResetAt: reset3h},
							}},
						},
					})
				}
				return
			}
			if r.URL.Query().Get("environment_id") != "" {
				_ = json.NewEncoder(w).Encode(api.AgyAccountState{
					CurrentAccountID:       "agy-main",
					QuotaSupported:         true,
					IsolatedQuotaSupported: true,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgyAccount{
					{ID: "agy-main", Name: "主力研发账号", Email: "luwei.dev@gmail.com", AuthMode: "OAuth", Current: true},
					{ID: "agy-backup", Name: "高并发备选池", Email: "astrorder.pool2@gmail.com", AuthMode: "OAuth", Current: false},
					{ID: "agy-team", Name: "团队共享配额", Email: "team.compute@corp.dev", AuthMode: "SSO", Current: false},
				},
			})

		// Rich Colab Compute
		case "/api/v1/ext/colab-compute/overview", "/api/v1/ext/colab-compute/refresh":
			_ = json.NewEncoder(w).Encode(api.ColabOverview{
				PluginEnabled: true,
				Account:       api.ColabAccountStatus{Connected: true, MaskedEmail: "luw***@gmail.com", SubscriptionTier: "Colab Pro+"},
				Quota: &api.ColabQuotaInfo{
					CurrentBalance:        142.5,
					ConsumptionRateHourly: 10.99,
					EstimatedHoursLeft:    13.0,
					AssignmentsCount:      1,
					EligibleGPUs:          []string{"G4", "H100", "A100", "L4", "T4"},
				},
				Runtimes: []api.ColabRuntimeInstance{
					{
						Endpoint:        "m-s-a100-9x2k1",
						Accelerator:     "NVIDIA A100-SXM4 40GB",
						MachineShape:    "High-RAM 83GB",
						ApproxCUPerHour: 10.99,
						ColabWebURL:     "https://colab.research.google.com/drive/demo",
						BoundJobTitle:   "Qwen2.5-Coder LoRA 微调 (Epoch 2/3)",
						RelayProtected:  true,
						DriveMounted:    true,
						Telemetry: &api.ColabGPUTelemetry{
							GPUName:     "NVIDIA A100-SXM4-40GB",
							VRAMUsedMB:  28640,
							VRAMTotalMB: 40960,
							VRAMPercent: 70,
							GPUUtilPct:  91,
						},
					},
				},
				Jobs: []api.ColabComputeJob{
					{
						ID:          "cj-101",
						Title:       "Qwen2.5-Coder LoRA 微调 (Epoch 2/3)",
						Mode:        "script",
						State:       "running",
						GPUPriority: []string{"G4", "H100", "A100", "L4"},
						AssignedGPU: "A100",
						ProgressPct: 68,
						StageLabel:  "Step 1,360 / 2,000 · loss=0.412",
						EstimatedCU: 14.2,
					},
					{
						ID:          "cj-102",
						Title:       "MiniMax H3 产品演示视频批量渲染",
						Mode:        "agent_managed",
						State:       "queued",
						GPUPriority: []string{"G4", "H100", "A100"},
						ProgressPct: 0,
						StageLabel:  "排队抢卡中 · 优先检测 G4 96GB 余量",
						EstimatedCU: 8.5,
					},
				},
			})

		// Rich Web Sentinel (OA Diff + Interactive Form Dropdowns + Sparkline Prices + Tabs)
		case "/api/v1/ext/web-sentinel/overview":
			_ = json.NewEncoder(w).Encode(api.WebSentinelOverview{
				PluginEnabled:      true,
				TokenConfigured:    true,
				TokenPreview:       "ws-9f8a***",
				ExtensionZipReady:  true,
				ExtensionOnline:    true,
				ExtensionTransport: "ws-bridge",
				TrackedSeriesCount: 2,
				ExtensionTabs: []api.WebSentinelTab{
					{TabID: 101, Title: "OA 协同审批中心 · 待办 (2)", URL: "https://oa.corp.local/workflow/inbox", Active: true},
					{TabID: 102, Title: "京东自营 · RTX 5090 D 监控", URL: "https://item.jd.com/1001298842.html", Active: false},
				},
				Stats: api.WebSentinelStats{TotalEvents: 18, TodayEvents: 5, TodosCreated: 2, IMPushes: 6, AuthAlerts: 0},
			})
		case "/api/v1/noosphere/preflight":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":                 "oa-audit-1",
						"source":             "oa_sentinel",
						"connector_name":     "企业 OA 哨兵",
						"autonomy_level":     "L2 · 需审批确认",
						"status":             "pending",
						"title":              "Q1 GPU 算力集群扩容预算审批单",
						"summary":            "研发效能组申请追加 2 台 A100 节点月度算力配额，需核验预算变更 Diff 并选择审批流向。",
						"triggered_redlines": []string{"单笔金额超 5 万元红线", "涉及核心生产集群配额变更"},
						"detail_fields": map[string]string{
							"申请单号": "OA-2026-8841",
							"申请人":  "陈明 · 基础架构组",
							"金额":   "¥68,000 / 月",
							"生效日期": "2026-01-01",
						},
						"detail_body":    "@@ 预算科目: 研发算力基础设施 @@\n- 当前月度预算: ¥40,000 (2x A100-40G)\n+ 变更后月度预算: ¥68,000 (4x A100-40G + 2TB NVMe)\n+ 预期收益: CI 构建与模型微调排队耗时下降 58%",
						"recommendation": "预算符合 Q1 原生工作台交付里程碑，建议批准并归属「核心平台研发」成本中心。",
						"form_fields": []map[string]any{
							{
								"key":      "decision",
								"label":    "审批结论",
								"kind":     "select",
								"options":  []string{"同意立项并放行", "退回补充 ROI 测算", "转交财务复核"},
								"required": true,
							},
							{
								"key":           "cost_center",
								"label":         "预算归属部门",
								"kind":          "select",
								"options":       []string{"核心平台研发", "基础架构部", "AI 实验室"},
								"current_value": "核心平台研发",
								"required":      true,
							},
						},
						"draft_form_values": map[string]string{
							"decision": "同意立项并放行",
						},
						"created_at": "2026-12-28T09:30:00Z",
					},
				},
			})
		case "/api/v1/ext/web-sentinel/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WebSentinelEvent{
					{
						ID:        "ev-1",
						RuleName:  "企业 OA 待审批监控",
						Source:    "oa",
						PageTitle: "OA 待办箱",
						Summary:   "检测到新审批单「Q1 GPU 算力集群扩容预算审批单」",
						Diff:      api.WebSentinelEventDiff{Before: "待办工单: 1", After: "待办工单: 2 (+OA-2026-8841)"},
						Timestamp: "2026-12-28T09:30:00Z",
					},
					{
						ID:        "ev-2",
						RuleName:  "核心接口响应监控",
						Source:    "api",
						PageTitle: "网关配额接口",
						Summary:   "月度模型限额自动上调至 25M TPM",
						Diff:      api.WebSentinelEventDiff{Before: "tpm_limit: 15000000", After: "tpm_limit: 25000000"},
						Timestamp: "2026-12-28T08:45:00Z",
					},
				},
			})
		case "/api/v1/ext/web-sentinel/series":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WebSentinelTrackedSeries{
					{
						Key:          "sku-rtx5090",
						Title:        "NVIDIA RTX 5090 D 32G 旗舰工作站显卡",
						Shop:         "JD 自营",
						Unit:         "¥",
						CurrentValue: 16499,
						MinValue:     16499,
						MaxValue:     19999,
						DeltaPercent: -9.8,
						IsAllTimeLow: true,
						Points: []api.WebSentinelSeriesPoint{
							{Timestamp: "12-22", Value: 19999},
							{Timestamp: "12-23", Value: 19499},
							{Timestamp: "12-24", Value: 18999},
							{Timestamp: "12-25", Value: 18299},
							{Timestamp: "12-26", Value: 17699},
							{Timestamp: "12-27", Value: 17199},
							{Timestamp: "12-28", Value: 16499},
						},
					},
				},
			})

		// Rich Bastion SSH (for 520px Sidecar)
		case "/api/v1/ext/bastion-ssh/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true, "policy": "manual", "xshell_bridge_script": "astrorder-xshell-bridge.js"})
		case "/api/v1/ext/bastion-ssh/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{
					{
						ID:             "bs-1",
						Title:          "prod-k8s-master",
						Host:           "10.18.4.12",
						Port:           22,
						Username:       "ops",
						ClientType:     "xshell",
						State:          "connected",
						BoundAgentID:   "agy-1",
						BoundSessionID: "sess-1",
					},
					{
						ID:         "bs-2",
						Title:      "staging-pg-01",
						Host:       "10.18.4.35",
						Port:       22,
						Username:   "dba",
						ClientType: "ssh",
						State:      "connected",
					},
				},
			})
		case "/api/v1/ext/bastion-ssh/sessions/bs-1/tail":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"output": strings.Join([]string{
					"ops@prod-k8s-master:~$ kubectl get nodes -o wide",
					"NAME              STATUS   ROLES           AGE   VERSION   INTERNAL-IP",
					"prod-k8s-master   Ready    control-plane   84d   v1.31.2   10.18.4.12",
					"prod-gpu-node01   Ready    gpu-worker      42d   v1.31.2   10.18.4.21",
					"prod-gpu-node02   Ready    gpu-worker      42d   v1.31.2   10.18.4.22",
					"ops@prod-k8s-master:~$ uptime",
					" 17:48:12 up 84 days,  6:14,  2 users,  load average: 0.42, 0.38, 0.31",
					"ops@prod-k8s-master:~$ df -h /var/lib/containerd",
					"Filesystem      Size  Used Avail Use% Mounted on",
					"/dev/nvme0n1p2  1.8T  612G  1.1T  36% /var/lib/containerd",
				}, "\n"),
			})
		case "/api/v1/ext/bastion-ssh/approvals":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionApprovalItem{
					{
						ID:           "ap-1",
						SessionID:    "bs-1",
						SessionTitle: "prod-k8s-master",
						Host:         "10.18.4.12",
						Command:      "systemctl reload nginx && nginx -t",
						Risk:         "write",
						Reason:       "更新 TLS 证书后平滑重载 Ingress 网关",
						CallerAgent:  "SRE Agent",
						Status:       "pending",
						CreatedAt:    "2026-12-28T09:44:00Z",
					},
				},
			})
		case "/api/v1/ext/bastion-ssh/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionAuditEntry{
					{ID: "ba-1", Timestamp: "2026-12-28T09:40:00Z", SessionID: "bs-1", Command: "kubectl get nodes -o wide", Risk: "readonly", Decision: "approved", ExitCode: 0, DurationMS: 38},
				},
			})

		// Rich GitLab CI (for 520px Sidecar)
		case "/api/v1/gitlab/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.GitLabInstance{
					{ID: "gl-1", Name: "Corp GitLab", Host: "gitlab.corp.local", TokenSet: true, Enabled: true, IsDefault: true},
				},
			})
		case "/api/v1/gitlab/pipelines":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelinesResponse{
				Configured: true,
				Matched:    true,
				Instance:   &api.GitLabInstance{ID: "gl-1", Name: "Corp GitLab", Host: "gitlab.corp.local"},
				Pipelines: []api.GitLabPipelineSummary{
					{ID: 101, Status: "failed", Ref: "main", ShortSHA: "a1b2c3d", MatchesHead: true, CommitTitle: "feat(mygo): 1:1 ops & plugins polish", AuthorName: "luwei", Duration: 124, CreatedAt: "2026-12-28T09:40:00Z", WebURL: "https://gitlab.corp.local/astrorder/core/-/pipelines/101"},
					{ID: 100, Status: "success", Ref: "main", ShortSHA: "9f8e7d6", CommitTitle: "fix(api): repair header return type", AuthorName: "luwei", Duration: 98, CreatedAt: "2026-12-28T08:15:00Z", WebURL: "https://gitlab.corp.local/astrorder/core/-/pipelines/100"},
				},
			})
		case "/api/v1/gitlab/pipelines/101":
			_ = json.NewEncoder(w).Encode(api.GitLabPipelineDetailResponse{
				Pipeline: api.GitLabPipelineSummary{ID: 101, Status: "failed", Ref: "main", ShortSHA: "a1b2c3d", CommitTitle: "feat(mygo): 1:1 ops & plugins polish", AuthorName: "luwei", Duration: 124, WebURL: "https://gitlab.corp.local/astrorder/core/-/pipelines/101"},
				Stages: []api.GitLabStageGroup{
					{
						Name:   "build",
						Status: "success",
						Jobs: []api.GitLabJobSummary{
							{ID: 200, Name: "go-build-linux", Stage: "build", Status: "success", Duration: 34, RunnerName: "runner-amd64-01"},
						},
					},
					{
						Name:   "test",
						Status: "failed",
						Jobs: []api.GitLabJobSummary{
							{ID: 201, Name: "go-test-race", Stage: "test", Status: "failed", Duration: 65, FailureReason: "script_failure", RunnerName: "runner-amd64-02"},
							{ID: 202, Name: "golangci-lint", Stage: "test", Status: "success", Duration: 25, AllowFailure: true, RunnerName: "runner-amd64-01"},
						},
					},
				},
			})
		case "/api/v1/gitlab/jobs/201/trace":
			_ = json.NewEncoder(w).Encode(api.GitLabJobTraceResponse{
				JobID:      201,
				TailLines:  200,
				TotalLines: 348,
				Truncated:  true,
				Trace: strings.Join([]string{
					"$ GOPROXY=off go test -race -count=1 ./internal/features/ops/...",
					"=== RUN   TestAccountsQuotaTilesAndRefreshSettings",
					"--- PASS: TestAccountsQuotaTilesAndRefreshSettings (0.14s)",
					"=== RUN   TestSentinelOAFormDropdownsAndValidation",
					"--- FAIL: TestSentinelOAFormDropdownsAndValidation (0.09s)",
					"    ops_test.go:1992: expected form_values[cost_center]=AI 实验室, got empty",
					"FAIL\tastrorder.dev/mygo/internal/features/ops\t1.42s",
					"ERROR: Job failed: exit status 1",
				}, "\n"),
			})

		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.SetDark(false)
	client := api.NewClientWithHTTP(srv.URL, "audit-snap-tok", srv.Client())
	page := NewPage(st, client, Callbacks{
		OnOpenSession:   func(string, string) {},
		OnOpenWebViewer: func(string, string) {},
	})

	// 1. audit_accounts.png, 2. audit_colab.png, 3. audit_sentinel.png (1440x900)
	t.Run("direct_views", func(t *testing.T) {
		activeDirect := ui.NewSignal(state.OpsTabAccounts)
		ttDirect := newOpsTester(t, func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			ui.Dynamic(func() {
				page.ViewDirect(activeDirect.Get())
			})
		}, 1440, 900)

		waitUntil(t, ttDirect, "audit_accounts hydrated", func() bool {
			return ttDirect.HasText("主力研发账号") && ttDirect.HasText("剩余 86%") && ttDirect.HasText("剩余 42%") && ttDirect.HasText("剩余 96%")
		})
		ttDirect.Frame()
		saveOpsAuditPNG(t, snapDir, "audit_accounts.png", ttDirect.Image())

		// 2. audit_colab.png (1440x900)
		activeDirect.Set(state.OpsTabColab)
		waitUntil(t, ttDirect, "audit_colab hydrated", func() bool {
			return ttDirect.HasText("Colab 算力台") && ttDirect.HasText("NVIDIA A100-SXM4 40GB") && ttDirect.HasText("142.5 CU") && ttDirect.HasText("G4")
		})
		ttDirect.Frame()
		saveOpsAuditPNG(t, snapDir, "audit_colab.png", ttDirect.Image())

		// 3. audit_sentinel.png (1440x900)
		activeDirect.Set(state.OpsTabWebSentinel)
		waitUntil(t, ttDirect, "audit_sentinel hydrated", func() bool {
			return ttDirect.HasText("Q1 GPU 算力集群扩容预算审批单") && ttDirect.HasText("同意立项并放行") && ttDirect.HasText("NVIDIA RTX 5090 D")
		})
		ttDirect.Frame()
		saveOpsAuditPNG(t, snapDir, "audit_sentinel.png", ttDirect.Image())
	})

	// 4 & 5. audit_bastion_sidecar.png & audit_gitlab_sidecar.png (520px Right Sidecar inside 1440x900 Workbench frame!)
	t.Run("sidecar_views", func(t *testing.T) {
		sidecarPanel := ui.NewSignal("bastion")
		ttSidecar := newOpsTester(t, func() {
			c := ui.Current()
			c.SetTheme(theme.UITheme(false))
			pal := theme.For(false)
			ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).Children(func() {
				// Simulated 920px main chat workbench column on the left
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Background(pal.CanvasBg), style.Padding(24), style.Gap(12)).Children(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						opsSkeuoIcon("chat", "chat", 26, pal.Orange)
						ui.Column().Style(style.Gap(2)).Children(func() {
							ui.Text("星序原生工作台 · 实时协作对话").Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
							ui.Text("右侧 520px Sidecar 插件面板与对话区并排联动").Style(style.FontSize(12), style.TextColor(pal.Muted))
						})
					})
					ui.Column().Style(style.Grow(1), style.Width(style.Percent(100)), style.Radius(12), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(20), style.Gap(10)).Children(func() {
						ui.Text("AI 工程师").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(pal.Orange))
						ui.Text("已在右侧 520px 工作台面板打开关联的运维/CI 工具。您可以直接核验命令输出、审批待办或查看失败流水线日志。").Style(style.FontSize(13), style.TextColor(pal.Ink))
					})
				})
				// Authentic 520px Right Sidecar Column
				ui.Column().Style(style.Width(520), style.Height(style.Fill), style.NoShrink(true), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 0, 1)).Children(func() {
					ui.Dynamic(func() {
						page.ViewSidecarPanel(sidecarPanel.Get())
					})
				})
			})
		}, 1440, 900)

		waitUntil(t, ttSidecar, "audit_bastion_sidecar hydrated", func() bool {
			return ttSidecar.HasText("prod-k8s-master") && ttSidecar.HasText("staging-pg-01") && ttSidecar.HasText("kubectl get nodes")
		})
		ttSidecar.Frame()
		saveOpsAuditPNG(t, snapDir, "audit_bastion_sidecar.png", ttSidecar.Image())

		sidecarPanel.Set("gitlab")
		waitUntil(t, ttSidecar, "audit_gitlab_sidecar hydrated", func() bool {
			return ttSidecar.HasText("Corp GitLab") && ttSidecar.HasText("go-test-race") && ttSidecar.HasText("HEAD")
		})
		// Load the failed job #201 (go-test-race) trace so the dark bottom Job Trace Dock shows live failure logs!
		page.fetchGitLabJobTrace(201, 200, page.gitlabQueryParams("gl-1", "", ""))
		waitUntil(t, ttSidecar, "audit_gitlab_sidecar trace loaded", func() bool {
			return ttSidecar.HasText("ERROR: Job failed: exit status 1")
		})
		ttSidecar.Frame()
		saveOpsAuditPNG(t, snapDir, "audit_gitlab_sidecar.png", ttSidecar.Image())
	})
}

// [DL-01 / DL-06] Verify Digest collects nested projects[].items from canonical backend DigestBundle
// and decodes built_in template JSON tag properly.
func TestDigestCollectProjectsBundleAndBuiltInTagContract(t *testing.T) {
	var mu sync.Mutex
	var generatedItems []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/digest/templates":
			// Real backend wire format uses "built_in" (snake_case).
			_, _ = w.Write([]byte(`{"items":[{"id":"weekly_exec","name":"周报 · 汇报版","built_in":true},{"id":"custom_1","name":"自定义模板","built_in":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/digest/history":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/digest/collect":
			// Real backend DigestBundle returns nested projects[].items with NO top-level items!
			_, _ = w.Write([]byte(`{
				"from":"2026-12-20","to":"2026-12-27",
				"projects":[
					{
						"project_key":"proj-a","project_name":"Astrorder",
						"items":[
							{"item_id":"it-a1","kind":"git_commit","title":"修复会议录音并发竞态","selected":true},
							{"item_id":"it-a2","kind":"meeting","title":"架构周会","selected":true}
						]
					},
					{
						"project_key":"proj-b","project_name":"Noosphere",
						"items":[
							{"item_id":"it-b1","kind":"session","title":"识海耳语联调","selected":true}
						]
					}
				],
				"stats":{"project_count":2,"commit_count":1,"meeting_count":1,"session_count":1}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/digest/generate":
			var body struct {
				Items []map[string]any `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			generatedItems = body.Items
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"title":    "真实素材简报",
				"model":    "deepseek-chat",
				"markdown": "# 真实素材简报\n\n已包含 3 条项目证据。",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabDigest)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1600)

	waitUntil(t, tt, "templates loaded with built_in decoded", func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return len(page.digest.templates) == 2 && page.digest.templates[0].Builtin && !page.digest.templates[1].Builtin
	})

	if err := tt.Click("一键采集素材"); err != nil {
		t.Fatalf("click 一键采集素材: %v", err)
	}
	waitUntil(t, tt, "nested projects[].items collected", func() bool {
		return tt.HasText("已采集 3 条素材") && tt.HasText("Astrorder (2)") && tt.HasText("Noosphere (1)")
	})

	if err := tt.Click("生成简报"); err != nil {
		t.Fatalf("click 生成简报: %v", err)
	}
	waitUntil(t, tt, "generate sent real collected items", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(generatedItems) == 3 && tt.HasText("已包含 3 条项目证据")
	})

	mu.Lock()
	defer mu.Unlock()
	for i, it := range generatedItems {
		if it["selected"] != true {
			t.Fatalf("item[%d] expected selected=true, got %+v", i, it)
		}
		if it["project_name"] == "" {
			t.Fatalf("item[%d] missing project_name propagated from parent project group: %+v", i, it)
		}
	}
}

// [DL-02] Verify Learning Radar spaced-repetition review buttons strictly emit backend-accepted outcomes
// ("remembered", "fuzzy", "mastered") and NEVER emit invalid "pass" or "again".
func TestLearningReviewButtonsMatchBackendOutcomeContract(t *testing.T) {
	var mu sync.Mutex
	var outcomes []string
	validOutcomes := map[string]bool{
		"enroll":     true,
		"fuzzy":      true,
		"remembered": true,
		"mastered":   true,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/learning/overview":
			_ = json.NewEncoder(w).Encode(api.LearningOverviewResponse{
				Stats: api.LearningOverviewStats{DueReviewCount: 1},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/learning/topics":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.LearningTopic{
					{
						ID:       "lt-contract-1",
						Title:    "Go Channel Memory Model",
						Category: "blackbox_code",
						Priority: "high",
						Status:   "review_due",
						Review:   api.LearningReviewState{Stage: 1, IntervalDays: 1},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/learning/topics/lt-contract-1/review":
			var body struct {
				Outcome string `json:"outcome"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if !validOutcomes[body.Outcome] {
				http.Error(w, `{"detail":"invalid outcome"}`, http.StatusBadRequest)
				return
			}
			mu.Lock()
			outcomes = append(outcomes, body.Outcome)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"topic": api.LearningTopic{ID: "lt-contract-1", Title: "Go Channel Memory Model", Status: "review_due"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})
	page.SetTab(state.OpsTabLearning)

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1800)

	waitUntil(t, tt, "topic loaded", func() bool {
		return tt.HasText("Go Channel Memory Model") && tt.HasText("复习通过")
	})

	for idx, btn := range []struct {
		label string
		want  string
	}{
		{"复习通过", "remembered"},
		{"略有模糊", "fuzzy"},
		{"完全掌握", "mastered"},
	} {
		if err := tt.Click(btn.label); err != nil {
			t.Fatalf("click %q: %v", btn.label, err)
		}
		wantCount := idx + 1
		waitUntil(t, tt, "review submitted "+btn.want, func() bool {
			mu.Lock()
			ok := len(outcomes) == wantCount
			mu.Unlock()
			page.mu.Lock()
			busy := page.learning.busy
			page.mu.Unlock()
			return ok && !busy && page.localRev().Peek() >= page.localRev().Version()
		})
		tt.Frame()
		mu.Lock()
		got := outcomes[idx]
		mu.Unlock()
		if got != btn.want {
			t.Fatalf("button %q sent outcome=%q, want %q", btn.label, got, btn.want)
		}
	}
}

func TestWave3OpsContractAndSafetyGuards(t *testing.T) {
	// 1. Colab GPU Catalog parses real backend AcceleratorSpec JSON fields accurately.
	catalog := buildColabCatalog(api.ColabOverview{
		Quota: &api.ColabQuotaInfo{EligibleGPUs: []string{"G4", "L4"}},
		Catalog: []map[string]any{
			{
				"id":                 "G4",
				"label":              "G4 (RTX PRO 6000 Blackwell)",
				"vram_label":         "96 GB",
				"approx_cu_per_hour": 11.20,
				"scarcity":           "high",
				"scarcity_label":     "紧俏",
			},
			{
				"id":                 "H100",
				"label":              "H100 (Hopper)",
				"vram_label":         "80 GB",
				"approx_cu_per_hour": 18.05,
				"scarcity":           "extreme",
				"scarcity_label":     "极难抢",
			},
		},
	})
	if len(catalog) != 2 {
		t.Fatalf("expected 2 catalog rows, got %d", len(catalog))
	}
	if catalog[0].GPU != "G4" || catalog[0].VRAM != "96 GB" || catalog[0].Tone != "high" || catalog[0].Scarcity != "紧俏" || !catalog[0].Eligible {
		t.Fatalf("unexpected G4 catalog row: %+v", catalog[0])
	}
	if catalog[1].GPU != "H100" || catalog[1].VRAM != "80 GB" || catalog[1].Tone != "high" || catalog[1].Scarcity != "极难抢" || catalog[1].Eligible {
		t.Fatalf("unexpected H100 catalog row: %+v", catalog[1])
	}

	// 2. DBX production write confirmation auto-resets after execution and on SQL change / connection switch.
	var (
		mu             sync.Mutex
		confirmedFlags []bool
	)
	dbxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/plugins/dbx-status":
			_ = json.NewEncoder(w).Encode(api.DBXStatus{Configured: true, Reachable: true})
		case "/api/v1/plugins/dbx-exec/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connections": []api.DBXConnection{{ID: "prod-pg", Name: "Prod PG", DBType: "postgres", IsProd: true}},
			})
		case "/api/v1/plugins/dbx-exec/databases":
			_ = json.NewEncoder(w).Encode(map[string]any{"databases": []string{"main"}})
		case "/api/v1/plugins/dbx-exec/schemas":
			_ = json.NewEncoder(w).Encode(map[string]any{"schemas": []string{"public"}})
		case "/api/v1/plugins/dbx-exec/bindings":
			_ = json.NewEncoder(w).Encode(map[string]any{"bindings": []any{}})
		case "/api/v1/plugins/dbx-exec/query":
			var req api.DBXQueryRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			confirmedFlags = append(confirmedFlags, req.Confirmed)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.DBXQueryResult{OK: true, ConnectionID: req.ConnectionID, Results: []api.DBXStatementResult{{RowCount: 1}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer dbxSrv.Close()

	st := state.NewStore()
	dbxClient := api.NewClientWithHTTP(dbxSrv.URL, "tok", dbxSrv.Client())
	page := NewPage(st, dbxClient, Callbacks{})
	page.SetTab(state.OpsTabDBX)
	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.View()
	}, 1360, 1400)

	waitUntil(t, tt, "prod dbx loaded", func() bool {
		return tt.HasText("Prod PG (postgres) [PROD]") && tt.HasText("确认写操作")
	})
	// Check confirm, execute once -> confirmed=true; immediately execute again -> confirmed MUST auto-reset to false!
	if err := tt.Click("确认写操作"); err != nil {
		t.Fatalf("click 确认写操作: %v", err)
	}
	tt.Frame()
	if err := tt.Click("执行 SQL"); err != nil {
		t.Fatalf("first exec SQL: %v", err)
	}
	waitUntil(t, tt, "first prod query sent", func() bool {
		mu.Lock()
		ok := len(confirmedFlags) == 1
		mu.Unlock()
		page.mu.Lock()
		busy := page.dbx.executing
		page.mu.Unlock()
		return ok && !busy
	})
	tt.Frame()
	if err := tt.Click("执行 SQL"); err != nil {
		t.Fatalf("second exec SQL: %v", err)
	}
	waitUntil(t, tt, "second prod query sent", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(confirmedFlags) == 2
	})
	mu.Lock()
	flags := append([]bool(nil), confirmedFlags...)
	mu.Unlock()
	if !flags[0] || flags[1] {
		t.Fatalf("expected DBX confirmed flags [true, false], got %v", flags)
	}

	// 3. Accounts switch active-session 409 conflict triggers confirmation banner before force switch,
	//    and manual single-account refresh passes manual=1.
	var (
		accMu          sync.Mutex
		switchConfirms []bool
		manualRefresh  bool
	)
	accSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/agy-accounts/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.AccountTarget{{ID: "local", Name: "Local"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agy-accounts":
			if r.URL.Query().Get("account_id") != "" {
				if r.URL.Query().Get("account_id") == "acc-2" && r.URL.Query().Get("manual") == "1" {
					accMu.Lock()
					manualRefresh = true
					accMu.Unlock()
				}
				_ = json.NewEncoder(w).Encode(api.AgyQuota{Plan: "Ultra"})
				return
			}
			if r.URL.Query().Get("environment_id") != "" {
				_ = json.NewEncoder(w).Encode(api.AgyAccountState{
					CurrentAccountID:       "acc-1",
					QuotaSupported:         true,
					IsolatedQuotaSupported: true,
					QuotaCurrentOnly:       true,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgyAccount{
					{ID: "acc-1", Name: "Primary", Current: true},
					{ID: "acc-2", Name: "Backup", Current: false},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agy-accounts":
			var body struct {
				Action        string `json:"action"`
				ConfirmActive bool   `json:"confirm_active"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Action == "switch" {
				accMu.Lock()
				switchConfirms = append(switchConfirms, body.ConfirmActive)
				accMu.Unlock()
				if !body.ConfirmActive {
					http.Error(w, `{"error":"disconnect_refused","detail":"活跃会话正在运行"}`, http.StatusConflict)
					return
				}
				_ = json.NewEncoder(w).Encode(api.AccountSwitchResult{AccountID: "acc-2", Restarted: true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"account_id": "acc-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer accSrv.Close()

	accPage := NewPage(state.NewStore(), api.NewClientWithHTTP(accSrv.URL, "tok", accSrv.Client()), Callbacks{})
	accPage.SetTab(state.OpsTabAccounts)
	ttAcc := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		accPage.View()
	}, 1360, 1400)
	waitUntil(t, ttAcc, "accounts loaded", func() bool {
		return ttAcc.HasText("Backup") && ttAcc.HasText("切换账号")
	})

	// Manual refresh on non-active AGY account passes manual=1
	accPage.fetchAccountQuota("agy", "local", "acc-2", true)
	waitUntil(t, ttAcc, "manual=1 sent for acc-2", func() bool {
		accMu.Lock()
		ok := manualRefresh
		accMu.Unlock()
		accPage.mu.Lock()
		busy := accPage.accounts.busyAction
		accPage.mu.Unlock()
		return ok && !busy
	})
	ttAcc.Frame()

	// Click switch -> first sends confirm_active=false -> 409 -> shows confirmation banner -> click force confirm -> confirm_active=true!
	if err := ttAcc.Click("切换账号"); err != nil {
		t.Fatalf("click 切换账号: %v", err)
	}
	waitUntil(t, ttAcc, "active session switch confirm shown", func() bool {
		return ttAcc.HasText("确认强制切号")
	})
	if err := ttAcc.Click("确认强制切号"); err != nil {
		t.Fatalf("click 确认强制切号: %v", err)
	}
	waitUntil(t, ttAcc, "force switch completed", func() bool {
		accMu.Lock()
		defer accMu.Unlock()
		return len(switchConfirms) == 2 && !switchConfirms[0] && switchConfirms[1]
	})
	accPage.Close()
}
