package ops

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

// DL-04: Verify Learning Radar cold-start Mentor Bot onboarding card, weekly schedule
// configuration card, topic snooze/restore/delete, and scan run session jump.
func TestLearningRadarColdStartMentorBotAndWeeklySchedule(t *testing.T) {
	var (
		mu             sync.Mutex
		bootstrapped   bool
		savedCfg       *api.LearningScheduleConfig
		patchedTopic   map[string]any
		deletedTopicID string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		isBoot := bootstrapped
		curCfg := savedCfg
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/learning/overview":
			var mentor *api.BotSummary
			cfgMap := map[string]any{
				"enabled":               false,
				"weekday":               0,
				"time":                  "20:00",
				"lookback_days":         7,
				"misfire_catchup_hours": 48,
				"notify_dynamic_island": true,
				"signal_sources": map[string]any{
					"sessions": true,
					"git":      true,
					"failures": true,
					"meetings": true,
				},
			}
			if isBoot {
				mentor = &api.BotSummary{ID: "bot-official-mentor", Name: "成长导师", Slug: "learning-mentor"}
				cfgMap["mentor_bot_id"] = "bot-official-mentor"
			}
			if curCfg != nil {
				b, _ := json.Marshal(curCfg)
				_ = json.Unmarshal(b, &cfgMap)
			}
			_ = json.NewEncoder(w).Encode(api.LearningOverviewResponse{
				Config:    cfgMap,
				MentorBot: mentor,
				Stats:     api.LearningOverviewStats{PendingCount: 1},
				Runs: []api.LearningScanRun{
					{
						ID:             "scan-run-1",
						Trigger:        "scheduled",
						Status:         "completed",
						SessionKey:     "agy-1::scan-sess-99",
						EvidenceCount:  12,
						NewTopicsCount: 2,
						StartedAt:      "2027-01-02T08:00:00Z",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/learning/topics":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.LearningTopic{
					{
						ID:       "lt-cold-1",
						Title:    "SQLite WAL 事务边界",
						Category: "blackbox_code",
						Priority: "high",
						Status:   "open",
						WhyNow:   "排查并发导入回滚",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BotSummary{
					{ID: "bot-existing-1", Name: "架构评审 Bot", Slug: "arch-bot"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/learning/mentor-bot/bootstrap":
			mu.Lock()
			bootstrapped = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.LearningBootstrapMentorBotResponse{
				OK:      true,
				Created: true,
				Bot:     api.BotSummary{ID: "bot-official-mentor", Name: "成长导师", Slug: "learning-mentor"},
				Config: api.LearningScheduleConfig{
					MentorBotID:         "bot-official-mentor",
					Enabled:             true,
					Weekday:             0,
					Time:                "20:00",
					LookbackDays:        7,
					MisfireCatchupHours: 48,
					NotifyDynamicIsland: true,
					SignalSources:       api.LearningSignalSources{Sessions: true, Git: true, Failures: true, Meetings: true},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/learning/config":
			var cfg api.LearningScheduleConfig
			_ = json.NewDecoder(r.Body).Decode(&cfg)
			mu.Lock()
			cp := cfg
			savedCfg = &cp
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"config": cfg})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/learning/topics/lt-cold-1":
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			patchedTopic = patch
			mu.Unlock()
			stVal, _ := patch["status"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"topic": api.LearningTopic{ID: "lt-cold-1", Title: "SQLite WAL 事务边界", Status: stVal},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/learning/topics/lt-cold-1":
			mu.Lock()
			deletedTopicID = "lt-cold-1"
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Navigate(state.RouteOps, state.OpsTabLearning)
	client := api.NewClientWithHTTP(srv.URL, "tok-test", srv.Client())

	var openedAgent, openedSess string
	page := NewPage(st, client, Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			openedAgent = agentID
			openedSess = sessionID
		},
	})
	page.loadLearning()

	waitUntil := func(cond func() bool) bool {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return true
			}
			time.Sleep(15 * time.Millisecond)
		}
		return false
	}
	if !waitUntil(func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return page.learning.loaded && !page.learning.loading
	}) {
		t.Fatalf("timed out waiting for initial learning load")
	}

	tt := ui.NewTester(func() {
		page.View()
	}, 1280, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// 1. Cold-start state (no Mentor Bot bound) renders onboarding card + bootstrap button
	if !tt.HasText("冷启动引导 · 绑定成长导师 Bot") || !tt.HasText("一键创建官方成长导师 Bot") {
		t.Fatalf("expected cold-start Mentor Bot onboarding card, texts=%v", tt.Texts())
	}
	if !tt.HasText("绑定 架构评审 Bot") {
		t.Fatalf("expected existing bot quick-bind button in onboarding card, texts=%v", tt.Texts())
	}

	// 2. Trigger bootstrap Mentor Bot
	page.bootstrapLearningMentorBot()
	if !waitUntil(func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return !page.learning.bootstrapping && page.learning.overview.MentorBot != nil
	}) {
		t.Fatalf("timed out waiting for Mentor Bot bootstrap")
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("冷启动引导 · 绑定成长导师 Bot") {
		t.Fatalf("onboarding card should hide once Mentor Bot is bound")
	}

	// 3. Switch to 定时与历史 tab and verify Weekly Schedule Config Card + Scan Run Session Jump
	page.mu.Lock()
	page.learning.viewTab = "history"
	page.learning.scheduleDraft.Enabled = true
	page.learning.scheduleDraft.Weekday = 3
	page.learning.scheduleDraft.Time = "21:30"
	page.learning.scheduleDraft.LookbackDays = 14
	page.learning.scheduleDraft.SignalSources.Meetings = false
	page.mu.Unlock()
	page.bump()
	tt.Frame()
	tt.Frame()

	if !tt.HasText("每周定时扫描计划 & 成长导师 Bot") || !tt.HasText("保存定时计划") {
		t.Fatalf("expected weekly schedule config card in history tab, texts=%v", tt.Texts())
	}
	if !tt.HasText("进入会话") {
		t.Fatalf("expected scan run session jump button in history tab, texts=%v", tt.Texts())
	}

	// Click session jump on scan run
	if err := tt.Click("进入会话"); err != nil {
		t.Fatalf("click 进入会话: %v", err)
	}
	if openedAgent != "agy-1" || openedSess != "scan-sess-99" {
		t.Fatalf("expected scan run session jump to agy-1::scan-sess-99, got %q::%q", openedAgent, openedSess)
	}

	// Save weekly schedule config via PUT /api/v1/learning/config
	page.mu.RLock()
	draft := page.learning.scheduleDraft
	page.mu.RUnlock()
	page.saveLearningConfig(draft)
	if !waitUntil(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return savedCfg != nil
	}) {
		t.Fatalf("timed out waiting for PUT /api/v1/learning/config")
	}
	mu.Lock()
	gotCfg := *savedCfg
	mu.Unlock()
	if !gotCfg.Enabled || gotCfg.Weekday != 3 || gotCfg.Time != "21:30" || gotCfg.LookbackDays != 14 || gotCfg.SignalSources.Meetings {
		t.Fatalf("unexpected saved weekly schedule config: %+v", gotCfg)
	}

	// 4. Snooze & Delete topic actions
	page.updateLearningTopic("lt-cold-1", map[string]any{"status": "snoozed"})
	if !waitUntil(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return patchedTopic != nil && patchedTopic["status"] == "snoozed"
	}) {
		t.Fatalf("timed out waiting for topic snooze patch")
	}
	page.deleteLearningTopic("lt-cold-1")
	if !waitUntil(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return deletedTopicID == "lt-cold-1"
	}) {
		t.Fatalf("timed out waiting for topic delete")
	}
}
