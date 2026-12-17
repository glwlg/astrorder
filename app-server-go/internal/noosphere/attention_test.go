package noosphere

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/store"
)

func TestSelfAttentionRhythm(t *testing.T) {
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.Local)
	var totals []int
	for _, rate := range []float64{0, .25, .7, 1} {
		rng := rand.New(rand.NewPCG(3, 7))
		a := selfAttention{selfActivity: selfActivity{Limit: 10}}
		total := 0
		for day := 0; day < 30; day++ {
			for minute := 0; minute < 900; minute++ {
				now := start.AddDate(0, 0, day).Add(time.Duration(minute) * time.Minute)
				a.advance(now, rate, rng.IntN)
				if trigger, _ := a.choose(now.Unix(), ""); trigger != "" {
					if trigger != "心绪" || rate == 0 {
						t.Fatal(trigger, rate)
					}
					a.reserve(trigger, now.Unix(), "", rng.IntN)
					a.Running = false
				}
			}
			if a.Used > 6 {
				t.Fatal(a.Used)
			}
			total += a.Used
		}
		totals = append(totals, total)
	}
	t.Log("30 days: meeting, focused, normal, idle", totals)
	if totals[0] != 0 || totals[1] >= totals[2] || totals[2] >= totals[3] || totals[2] < 90 {
		t.Fatal(totals)
	}
	a := selfAttention{selfActivity: selfActivity{Limit: 3}}
	a.advance(start, .25, func(int) int { return 1 })
	a.advance(start.Add(time.Minute), 1, rand.IntN)
	a.advance(start.Add(5*time.Hour), 1, rand.IntN)
	if a.Remaining != 21*60-15 {
		t.Fatal("sleep or rate change consumed wrong interval", a.Remaining)
	}
	a.Used = 3
	a.advance(start.Add(-24*time.Hour), 1, rand.IntN)
	if a.Used != 3 {
		t.Fatal("clock rollback restored quota")
	}
}

func TestSelfAttentionRelatedChangesAndRelease(t *testing.T) {
	a := selfAttention{}
	a.Topics = []selfTopic{{ID: "t", Title: "预算", Due: 7200}}
	facts := []selfFact{{Source: "共享 · 近期记录", Text: "预算待确认"}}
	a.Known = factKeys(facts)
	if a.relatedTopic(facts, factKeys(facts)) != -1 {
		t.Fatal("unchanged fact advanced a topic")
	}
	facts = append(facts, selfFact{Source: "共享 · 近期记录", Text: "预算已批复"})
	if a.relatedTopic(facts, factKeys(facts)) != 0 {
		t.Fatal("new evidence missed")
	}
	a.Topics[0].Snoozed = true
	if a.relatedTopic(facts, factKeys(facts)) != -1 {
		t.Fatal("snoozed topic woken")
	}
	s := selfSession{attention: a}
	r := NewRepository(nil, nil)
	if err := r.changeAttention(context.Background(), &s, selfAction{Action: "release", TopicID: "t"}); err != nil {
		t.Fatal(err)
	}
	s.attention.apply(selfThought{Topic: "预 算", Note: "不要复活"}, -1, 100)
	if len(s.attention.Topics) != 0 {
		t.Fatal("released topic resurrected")
	}
}

func TestSelfAttentionTurns(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 1, 2, 9, 0, 0, 0, time.Local)
	opts := Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }}
	h := NewHandler(opts)
	voice := false
	h.SetSelfVoiceActive(func() bool { return voice })
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		if strings.Contains(string(raw), "never-send") || strings.Contains(string(raw), `"tools"`) {
			t.Error("leaked context")
		}
		if strings.Contains(string(raw), `"max_tokens"`) || strings.Contains(string(raw), `"max_completion_tokens"`) {
			t.Error("background turn overrode the provider output limit")
		}
		result := `{}`
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(string(raw), "感知") || !strings.Contains(string(raw), "新目标") {
				t.Error("missing authorized delta")
			}
			result = `{"topic":"苗圃","note":"等新资料","draft":"未发送","revisit_hours":2}`
		case 2:
			if !strings.Contains(string(raw), "惦记") || !strings.Contains(string(raw), "预算") {
				t.Error("incorrect priority")
			}
		case 3:
			http.Error(w, `unsupported parameter: reasoning_effort`, 400)
			return
		default:
			t.Error("extra model call")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": result}}}})
	}))
	defer srv.Close()
	cfg := aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}
	if _, err := aiprovider.SaveConfig(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "林远"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AddMemory(ctx, Memory{RealmID: "realm_life", Kind: "decision", Title: "never-send", Content: "never-send"}); err != nil {
		t.Fatal(err)
	}
	tick := func(minutes int) {
		t.Helper()
		now = now.Add(time.Duration(minutes) * time.Minute)
		if err := h.tickSelf(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	state := func() selfSession { t.Helper(); return selfRequest(t, h, "", 200) }
	s := selfRequest(t, h, `{"revision":0,"action":"initialize"}`, 200)
	tick(0)
	if s.Activity == nil || s.Activity.Enabled || calls.Load() != 0 {
		t.Fatal("auto-enabled")
	}
	selfRequest(t, h, `{"revision":1,"action":"enable","daily_limit":6}`, 400)
	selfRequest(t, h, fmt.Sprintf(`{"revision":1,"action":"enable","daily_limit":2,"unmetered":true,"preview":%q}`, s.Preview), 200)
	tick(0)
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "林远", Tagline: "新目标"}); err != nil {
		t.Fatal(err)
	}
	tick(1)
	tick(9)
	if calls.Load() != 0 {
		t.Fatal("no debounce")
	}
	voice = true
	tick(1)
	if calls.Load() != 0 {
		t.Fatal("meeting was interrupted")
	}
	voice = false
	tick(1)
	s = state()
	if s.Activity.Used != 1 || len(s.Activity.Topics) != 1 || s.Activity.Topics[0].Draft != "未发送" || s.Stale {
		t.Fatalf("%+v", s.Activity)
	}
	first := s.Activity.Topics[0]
	request := func(body string) selfSession {
		t.Helper()
		return selfRequest(t, h, fmt.Sprintf(`{"revision":%d,`, state().Revision)+body+"}", 200)
	}
	request(`"action":"remember","topic":"预算","hours":1`)
	request(`"action":"remember","topic":"预 算","hours":1`)
	request(`"action":"rotate"`)
	h = NewHandler(opts)
	tick(121)
	s = state()
	if s.Activity.Used != 2 || len(s.Activity.Topics) != 2 || !s.Activity.Topics[1].User || s.Activity.Topics[1].Due <= now.Unix() {
		t.Fatal(s.Activity)
	}
	tick(60)
	if calls.Load() != 2 {
		t.Fatal("budget exceeded")
	}
	request(fmt.Sprintf(`"action":"snooze","topic_id":%q,"hours":24`, first.ID))
	if !state().Activity.Topics[0].Snoozed {
		t.Fatal("not snoozed")
	}
	request(fmt.Sprintf(`"action":"release","topic_id":%q`, first.ID))
	request(`"action":"pause"`)
	tick(24 * 60)
	if calls.Load() != 2 {
		t.Fatal("paused")
	}
	request(`"action":"resume"`)
	tick(0)
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "林远", Tagline: "再变化"}); err != nil {
		t.Fatal(err)
	}
	tick(1)
	tick(10)
	tick(60)
	s = state()
	if s.Activity.Enabled || s.Activity.Used != 1 || calls.Load() != 3 || len(s.Activity.Topics) != 1 || !strings.Contains(s.Activity.Status, "HTTP 400") {
		t.Fatal(s.Activity, calls.Load())
	}
	var n int
	if err := st.DB().QueryRow(`SELECT (SELECT count(*) FROM messages)+(SELECT count(*) FROM events)+(SELECT count(*) FROM session_schedules)`).Scan(&n); err != nil || n != 0 {
		t.Fatal("published private turn", err, n)
	}
}

func TestSelfAttentionPauseFromOpenPanel(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	clock := time.Date(2026, 3, 8, 10, 0, 0, 0, time.Local)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return clock }})
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		close(entered)
		select {
		case <-req.Context().Done():
			close(cancelled)
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}); err != nil {
		t.Fatal(err)
	}
	s := selfRequest(t, h, `{"revision":0,"action":"initialize"}`, 200)
	selfRequest(t, h, fmt.Sprintf(`{"revision":1,"action":"enable","daily_limit":2,"unmetered":true,"preview":%q}`, s.Preview), 200)
	panel := selfRequest(t, h, `{"revision":2,"action":"remember","topic":"育苗","hours":1}`, 200)
	clock = clock.Add(time.Hour)
	done := make(chan error, 1)
	go func() { h.selfMu.Lock(); defer h.selfMu.Unlock(); done <- h.tickSelf(ctx, clock) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("did not start", err)
	case <-time.After(5 * time.Second):
		t.Fatal("not running")
	}
	selfRequest(t, h, `{"revision":2,"action":"pause"}`, 409)
	selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"pause"}`, panel.Revision), 200)
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("background HTTP still running")
	}
	if err := <-done; err != nil && !errors.Is(err, errSelfConflict) {
		t.Fatal(err)
	}
	v := selfRequest(t, h, "", 200)
	if !v.Paused || !v.Activity.Enabled || v.Activity.Used != 1 || v.Activity.Topics[0].Note != "" {
		t.Fatal(v.Activity)
	}
	selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"resume"}`, v.Revision), 200)
	selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"disable"}`, panel.Revision), 409)
}

func TestSelfAttentionInterruptedReservation(t *testing.T) {
	ctx := context.Background()
	opts := Options{Store: openTestStore(t), DataDir: t.TempDir()}
	h := NewHandler(opts)
	selfRequest(t, h, `{"revision":0,"action":"initialize"}`, 200)
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.attention.Enabled = true
	s.attention.reserve("心绪", time.Now().Unix(), "hash", rand.IntN)
	s.attention.Runs = []privateRun{{ID: "interrupted", State: "running", Requests: 1}}
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	h = NewHandler(opts)
	if err := h.tickSelf(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	recovered, err := h.repo.loadSelf(ctx)
	if err != nil || recovered.attention.Enabled || recovered.attention.Used != 1 || recovered.attention.Running {
		t.Fatal(err, recovered.attention)
	}
	if len(recovered.attention.Runs) != 1 || recovered.attention.Runs[0].State != "uncertain" {
		t.Fatal("missing private recovery audit")
	}
	if err := h.repo.saveSelf(ctx, &s, false); !errors.Is(err, errSelfConflict) {
		t.Fatal("late callback accepted", err)
	}
}

func TestSelfRateWeekendAndPostLongTask(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir()})
	voice := false
	h.SetSelfVoiceActive(func() bool { return voice })

	weekday := time.Date(2026, 2, 2, 11, 0, 0, 0, time.Local) // Monday
	weekend := time.Date(2026, 2, 7, 11, 0, 0, 0, time.Local) // Saturday

	if r, err := h.selfRate(ctx, weekday); err != nil || r != 1 {
		t.Fatalf("weekday idle = %v (%v), want 1", r, err)
	}
	if r, err := h.selfRate(ctx, weekend); err != nil || r != 1.25 {
		t.Fatalf("weekend idle = %v (%v), want 1.25", r, err)
	}
	voice = true
	if r, err := h.selfRate(ctx, weekend); err != nil || r != 0 {
		t.Fatalf("voice active = %v (%v), want 0", r, err)
	}
	voice = false

	// Short completed task (2 min) does not trigger post-long-task recovery boost.
	if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "cmd-short", "agent_id": "a", "session_id": "s1", "action": "send", "text": "quick"}, "completed"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, `UPDATE commands SET created_at=?, updated_at=? WHERE id='cmd-short'`,
		weekday.Add(-5*time.Minute).UTC().Format("2006-01-02 15:04:05.000000"),
		weekday.Add(-3*time.Minute).UTC().Format("2006-01-02 15:04:05.000000")); err != nil {
		t.Fatal(err)
	}
	if r, err := h.selfRate(ctx, weekday); err != nil || r != 1 {
		t.Fatalf("short completed task = %v (%v), want 1", r, err)
	}

	// Long completed task (15 min) finished 5 min ago triggers 1.25x post-task window even with recent session update.
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s1", "agent_id": "a", "title": "t", "status": "idle", "updated_at": weekday.Add(-5 * time.Minute).UTC().Format("2006-01-02 15:04:05.000000")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateCommand(ctx, map[string]any{"id": "cmd-long", "agent_id": "a", "session_id": "s1", "action": "send", "text": "deep"}, "completed"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, `UPDATE commands SET created_at=?, updated_at=? WHERE id='cmd-long'`,
		weekday.Add(-20*time.Minute).UTC().Format("2006-01-02 15:04:05.000000"),
		weekday.Add(-5*time.Minute).UTC().Format("2006-01-02 15:04:05.000000")); err != nil {
		t.Fatal(err)
	}
	if r, err := h.selfRate(ctx, weekday); err != nil || r != 1.25 {
		t.Fatalf("post-long-task = %v (%v), want 1.25", r, err)
	}
	// After the 20-minute window passes, rate returns to normal idle 1.0.
	if r, err := h.selfRate(ctx, weekday.Add(20*time.Minute)); err != nil || r != 1 {
		t.Fatalf("after recovery window = %v (%v), want 1", r, err)
	}
	// Stale same-day RFC3339 ('T') timestamps must never compare >= space-formatted cutoff and stick rate at 0.25.
	staleSameDay := weekday.Add(-4 * time.Hour).UTC().Format(time.RFC3339Nano)
	for i := range 6 {
		if _, err := st.UpsertSession(ctx, map[string]any{
			"id":         fmt.Sprintf("stale-rfc3339-%d", i),
			"agent_id":   "a",
			"title":      "t",
			"status":     "idle",
			"updated_at": staleSameDay,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := h.selfRate(ctx, weekday.Add(20*time.Minute)); err != nil || r != 1 {
		t.Fatalf("stale RFC3339 sessions caused false busy rate = %v (%v), want 1", r, err)
	}
}

func TestAutonomousThoughtDeduplicatesSameBasisAndSimilarTitles(t *testing.T) {
	a := &selfAttention{}
	facts := []selfFact{{Source: "个人画像 · 自述", Text: "统筹架构小组并逐步退出运维A/B岗"}}
	a.apply(selfThought{
		Topic:     "工作重心过渡期的节奏",
		Note:      "首次判断",
		FactIndex: 1,
		facts:     facts,
	}, -1, 1000)
	// Same evidence basis with completely different wording must fold into the existing topic.
	a.apply(selfThought{
		Topic:     "过渡期A/B岗收敛与架构研发聚焦",
		Note:      "换词重复判断",
		Question:  "是否有明确交接节点？",
		FactIndex: 1,
		facts:     facts,
	}, -1, 2000)
	if len(a.Topics) != 1 {
		t.Fatalf("expected same-basis autonomous thoughts to fold into 1 topic, got %d", len(a.Topics))
	}
	if a.Topics[0].Unchanged == 0 {
		t.Fatalf("expected unchanged counter to advance on same-basis repeat")
	}
	// Similar rephrased title without FactIndex must also fold instead of duplicating.
	b := &selfAttention{}
	b.apply(selfThought{Topic: "过渡期A/B岗收敛与架构研发聚焦", Note: "一"}, -1, 1000)
	b.apply(selfThought{Topic: "过渡期A/B岗退出与架构聚焦", Note: "二"}, -1, 2000)
	if len(b.Topics) != 1 {
		t.Fatalf("expected similar-title autonomous thoughts to fold into 1 topic, got %d", len(b.Topics))
	}
}

func TestAllowAgentAndRememberSucceedDuringBackgroundTurn(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/test.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "local-codex",
		"kind":          "codex",
		"name":          "Codex 本地",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 16, 14, 0, 0, 0, time.Local)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }})
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "陆远", Tagline: "系统架构师"}); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	h.SetSelfNativeAgent(
		func(_ context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			close(entered)
			<-release
			return SelfNativeTurnResult{
				SessionID: "native-bg-1",
				Content:   `{"topic":"后台新想法","note":"并发期间产出且不应被丢弃","revisit_hours":24}`,
				Model:     "原生 Agent · Codex 本地",
				Created:   true,
			}, nil
		},
		nil,
	)

	rev0 := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev0, Realms: []string{}}); err != nil {
		t.Fatal(err)
	}
	s, _ := h.repo.loadSelf(ctx)
	rev := s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "set_agent", Revision: &rev, AgentID: "local-codex"}); err != nil {
		t.Fatal(err)
	}
	s, _ = h.repo.loadSelf(ctx)
	_ = h.repo.selfEvidence(ctx, &s)
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 6}); err != nil {
		t.Fatal(err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "allow_study", Revision: &rev}); err != nil {
		t.Fatal(err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "remember", Revision: &rev, Topic: "配置边界课题", Hours: 24}); err != nil {
		t.Fatal(err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	topicID := s.attention.Topics[0].ID
	if err := h.updateSelf(ctx, selfAction{Action: "research", Revision: &rev, TopicID: topicID}); err != nil {
		t.Fatal(err)
	}
	// Open page holds pre-turn revision before background mood fires.
	s, _ = h.repo.loadSelf(ctx)
	preTurnRev := s.Revision
	// Force mood turn to trigger immediately while topic is still future-due.
	s.attention.Topics[0].Due = now.Add(12 * time.Hour).Unix()
	s.attention.Day = now.Local().Format(time.DateOnly)
	s.attention.LastTick = now.Unix()
	s.attention.Remaining = 0
	if err := h.repo.saveSelfClock(ctx, &s); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		h.selfMu.Lock()
		defer h.selfMu.Unlock()
		done <- h.tickSelf(ctx, now)
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("tickSelf returned early before calling agent: %v", err)
	}

	// While background mood is mid-flight (selfMu held & revision bumped by +1),
	// user toggles allow_agent using pre-turn revision AND adds a new reminder!
	if err := h.updateSelf(ctx, selfAction{Action: "allow_agent", Revision: &preTurnRev, TopicID: topicID}); err != nil {
		t.Fatalf("allow_agent during background turn failed: %v", err)
	}
	mid, _ := h.repo.loadSelf(ctx)
	midRev := mid.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "remember", Revision: &midRev, Topic: "临时新增惦记", Hours: 12}); err != nil {
		t.Fatalf("remember during background turn failed: %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("background tickSelf failed after concurrent edits: %v", err)
	}

	after, _ := h.repo.loadSelf(ctx)
	if after.attention.Running {
		t.Fatalf("expected Running=false after background turn completed")
	}
	if after.attention.NativeSession != "native-bg-1" {
		t.Fatalf("expected NativeSession preserved, got %q", after.attention.NativeSession)
	}
	var gotAgent, gotRemember, gotBg bool
	for _, tp := range after.attention.Topics {
		if tp.ID == topicID && tp.AgentSession != "" {
			gotAgent = true
		}
		if tp.Title == "临时新增惦记" {
			gotRemember = true
		}
		if tp.Title == "后台新想法" {
			gotBg = true
		}
	}
	if !gotAgent || !gotRemember || !gotBg {
		t.Fatalf("expected all 3 preserved (agent=%v remember=%v bg=%v), topics=%+v", gotAgent, gotRemember, gotBg, after.attention.Topics)
	}
}
