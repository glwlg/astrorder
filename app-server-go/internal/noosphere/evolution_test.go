package noosphere

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
)

func TestSelfLongReview(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.Local)
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }, Authorizer: allowAllAuth{}})
	r := h.repo
	var calls atomic.Int32
	var stopRevision int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		if strings.Contains(string(raw), "never-send") {
			t.Error("private data left its scope")
		}
		answer := `{}`
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(string(raw), "先做小样") || !strings.Contains(string(raw), "再核实需求") {
				t.Error("missing calibrated evidence")
			}
			answer = `{"earlier":1,"later":2,"insight":"偏向先验证","change":"开始缩小投入","goal":"每月验证一个想法","question":"是否仍然适用？"}`
		case 2:
			if strings.Contains(string(raw), "已校准的决策") || strings.Contains(string(raw), "偏向先验证") {
				t.Error("review leaked into ordinary mood")
			}
		case 3:
			if !strings.Contains(string(raw), "偏向先验证") {
				t.Error("did not revisit prior hypothesis")
			}
			answer = `{"earlier":1,"later":3,"insight":"改为先核实需求"}`
		case 4:
			if strings.Contains(string(raw), "改为先核实需求") {
				t.Error("superseded hypothesis reused")
			}
			if err := h.updateSelf(ctx, selfAction{Action: "stop_review", RealmID: "realm_garden", Revision: &stopRevision}); err != nil {
				t.Error(err)
			}
			answer = `{"earlier":1,"later":3,"insight":"迟到的判断"}`
		default:
			t.Error("extra request")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": answer}}}})
	}))
	defer srv.Close()
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}); err != nil {
		t.Fatal(err)
	}
	const rid = "realm_garden"
	if _, err := r.UpsertRealm(ctx, Realm{ID: rid, Name: "园艺", Isolation: "shared"}); err != nil {
		t.Fatal(err)
	}
	date := func(days int) string { return now.AddDate(0, 0, -days).Format(time.RFC3339) }
	records := []DecisionRecord{
		{ID: "b", RealmID: rid, DecidedAt: date(10), Title: "样例", Verdict: "先做小样", Outcome: "accurate", CalibratedAt: date(2), ReadyScript: "never-send"},
		{ID: "a", RealmID: rid, DecidedAt: date(40), Title: "第一次", Verdict: "直接投入", Outcome: "regret", Lesson: "再核实需求", CalibratedAt: date(30)},
		{ID: "c", RealmID: "realm_work", DecidedAt: date(12), Title: "never-send", Verdict: "其他领域", Outcome: "partial", CalibratedAt: date(9)},
		{ID: "d", RealmID: rid, DecidedAt: date(10), Title: "never-send", Verdict: "未校准", Outcome: "pending"},
		{ID: "e", RealmID: rid, DecidedAt: date(200), Title: "never-send", Verdict: "过期", Outcome: "accurate", CalibratedAt: date(8)},
	}
	save := func() {
		t.Helper()
		if err := r.saveAllDecisions(ctx, records); err != nil {
			t.Fatal(err)
		}
	}
	save()
	view := func() selfSession { t.Helper(); return selfRequest(t, h, "", 200) }
	act := func(name, preview string, status int) selfSession {
		t.Helper()
		return selfRequest(t, h, fmt.Sprintf(`{"action":%q,"realm_id":"realm_garden","revision":%d,"preview":%q}`, name, view().Revision, preview), status)
	}
	s := selfRequest(t, h, `{"action":"initialize","realm_ids":["realm_garden"],"revision":0}`, 200)
	s = selfRequest(t, h, fmt.Sprintf(`{"action":"enable","daily_limit":4,"unmetered":true,"revision":1,"preview":%q}`, s.Preview), 200)
	if s.LongReview != nil {
		t.Fatal("implicit opt-in")
	}
	selfRequest(t, h, `{"action":"preview_review","revision":2,"realm_id":"realm_work"}`, 409)
	v := act("preview_review", "", 200).LongReview
	if v == nil || v.Enabled || len(v.Cases) != 2 || v.Cases[0].Title != "第一次" || !v.Ready || v.accepts(reviewAnswer{Insight: "凭空判断", Earlier: 1, Later: 3}) {
		t.Fatal(v)
	}
	records[0].Lesson = "继续验证"
	save()
	act("allow_review", v.Preview, 409)
	v = view().LongReview
	act("allow_review", v.Preview, 200)
	if calls.Load() != 0 {
		t.Fatal("preview spent quota")
	}
	mood := func() error {
		t.Helper()
		s, err := r.loadSelf(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s.attention.Day = now.Format(time.DateOnly)
		s.attention.Remaining = 0
		if err = r.saveSelf(ctx, &s, false); err != nil {
			t.Fatal(err)
		}
		stopRevision = s.Revision
		return h.tickSelf(ctx, now)
	}
	if err := mood(); err != nil {
		t.Fatal(err)
	}
	s = view()
	if s.LongReview.Answer == nil || s.LongReview.Answer.Insight != "偏向先验证" || s.Activity.Used != 1 || s.Activity.Moods != 1 || len(s.Activity.Topics) != 0 {
		t.Fatal(s.LongReview, s.Activity)
	}
	if ps, err := r.ListProposals(ctx, rid, ""); err != nil || len(ps) != 0 {
		t.Fatal("private inference published", err)
	}
	act("rotate", "", 200)
	act("propose_insight", v.Preview, 200)
	act("propose_insight", v.Preview, 200)
	act("propose_goal", v.Preview, 200)
	ps, err := r.ListProposals(ctx, rid, "pending")
	if err != nil || len(ps) != 2 {
		t.Fatal(ps, err)
	}
	for _, p := range ps {
		raw, _ := json.Marshal(p)
		if strings.Contains(string(raw), "再核实需求") || strings.Contains(string(raw), "是否仍然适用") {
			t.Fatal(p)
		}
		if p.Kind == "memory" {
			_, x, err := r.ResolveProposal(ctx, p.ID, "accept", map[string]any{"summary": "本人确认的认识"})
			if err != nil || x.(Memory).Kind != "insight" || x.(Memory).Content != "本人确认的认识" {
				t.Fatal(x, err)
			}
		} else {
			if _, err := r.UpsertEntity(ctx, Entity{RealmID: rid, Kind: "goal", Name: p.Title, Status: "done"}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := r.ResolveProposal(ctx, p.ID, "accept", nil); !errors.Is(err, ErrInvalidInput) {
				t.Fatal("overwrote existing goal", err)
			}
			_, x, err := r.ResolveProposal(ctx, p.ID, "accept", map[string]any{"title": "新目标"})
			if err != nil || x.(Entity).Name != "新目标" || x.(Entity).Kind != "goal" {
				t.Fatal(x, err)
			}
		}
	}
	records = append(records, DecisionRecord{ID: "f", RealmID: rid, DecidedAt: date(1), Title: "第二轮", Verdict: "修正", Outcome: "partial", CalibratedAt: date(0)})
	save()
	if view().LongReview.Answer != nil {
		t.Fatal("stale answer exposed")
	}
	act("propose_goal", v.Preview, 409)
	// The accepted goal changes the ordinary fact preview. Reconcile it before testing idle turns.
	s, err = r.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.selfEvidence(ctx, &s); err != nil {
		t.Fatal(err)
	}
	s.attention.Seen = s.evidenceHash
	if err = r.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if err := mood(); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 7)
	if err := mood(); err != nil {
		t.Fatal(err)
	}
	if v := view().LongReview; v.Answer == nil || v.Answer.Insight != "改为先核实需求" {
		t.Fatal(v)
	}
	records[0].Lesson = "已修正"
	save()
	now = now.AddDate(0, 0, 7)
	if err := mood(); !errors.Is(err, errSelfConflict) {
		t.Fatal("late callback not fenced", err)
	}
	if view().LongReview != nil || calls.Load() != 4 {
		t.Fatal("revoked review resurrected", calls.Load())
	}
}

func TestSelfMindstream(t *testing.T) {
	ctx := context.Background()
	clock := time.Date(2026, 4, 1, 12, 0, 0, 0, time.Local)
	h := NewHandler(Options{Store: openTestStore(t), DataDir: t.TempDir(), Now: func() time.Time { return clock }, Authorizer: allowAllAuth{}})
	realm, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_garden", Name: "园艺", Isolation: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	selfRequest(t, h, `{"action":"initialize","realm_ids":["realm_garden"],"revision":0}`, 200)
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.attention.Topics = []selfTopic{
		{ID: "garden", RealmID: realm.ID, Title: "育苗", User: true, Research: true, Note: "复查种子", Draft: "过期草稿", DraftAt: clock.Unix() - 90000, PublicQuery: "never-send", AgentSession: "never-send", topicFeedback: topicFeedback{Correction: "never-send"}},
		{ID: "other", Title: "全局内容", User: true},
	}
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	flow := func(scope, action, id string, code int) string {
		t.Helper()
		var body string
		method := "GET"
		if action != "" {
			method = "PATCH"
			cur, err := h.repo.loadSelf(ctx)
			if err != nil {
				t.Fatal(err)
			}
			body = fmt.Sprintf(`{"action":%q,"revision":%d,"topic_id":%q,"hours":24}`, action, cur.Revision, id)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, BasePath+"/self?flow=1&realm_id="+scope, strings.NewReader(body)))
		if w.Code != code || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	payload := flow(realm.ID, "", "", 200)
	if !strings.Contains(payload, "复查种子") || strings.Contains(payload, "全局内容") || strings.Contains(payload, "never-send") || strings.Contains(payload, "过期草稿") {
		t.Fatal(payload)
	}
	flow(realm.ID, "release", "other", 409)
	if !strings.Contains(flow(realm.ID, "snooze", "garden", 200), `"snoozed":true`) {
		t.Fatal("not deferred")
	}
	if !strings.Contains(flow(realm.ID, "revisit", "garden", 200), fmt.Sprintf(`"due":%d`, clock.Unix())) {
		t.Fatal("not rescheduled")
	}
	payload = flow(realm.ID, "release", "garden", 200)
	if !strings.Contains(payload, "育苗") || strings.Contains(payload, "复查种子") || strings.Contains(payload, "never-send") {
		t.Fatal(payload)
	}
	flow(realm.ID, "reopen", "garden", 200)
	flow(realm.ID, "reopen", "garden", 409)
	v := selfRequest(t, h, "", 200).Activity.Topics[1]
	if v.ID == "garden" || !v.User || v.RealmID != realm.ID || v.Research || v.AgentSession != "" || v.PublicQuery != "" || v.Draft != "" || v.Note != "" || v.Correction != "" {
		t.Fatal(v)
	}
	flow(realm.ID, "release", v.ID, 200)
	clock = clock.Add(30 * 24 * time.Hour)
	if strings.Contains(flow("", "", "", 200), "育苗") {
		t.Fatal("expired release visible")
	}
	flow(realm.ID, "reopen", v.ID, 409)
	realm.Isolation = "strict"
	if _, err := h.repo.UpsertRealm(ctx, realm); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(flow("", "", "", 200), "全局内容") {
		t.Fatal("scope loss exposed flow")
	}
}

func TestSelfReviewDecay(t *testing.T) {
	const day = 86400
	now := int64(50 * day)
	a := selfAttention{}
	out := selfThought{Topic: "育苗", Note: "旧判断", Hours: 1, FactIndex: 1, facts: []selfFact{{Source: "记录", Text: "种子未到"}}}
	a.apply(out, -1, now)
	out.Note, out.Question, out.facts[0].Text = "新判断", "何时播种？", "已到货"
	now += 3600
	a.apply(out, 0, now)
	if v := a.Topics[0]; v.Basis != "记录：已到货" || v.Previous != "旧判断" || v.Question != out.Question || v.Unchanged != 0 {
		t.Fatal(v)
	}
	for _, days := range []int64{1, 3, 7, 0} {
		now = a.Topics[0].Due
		a.apply(out, 0, now)
		v := a.Topics[0]
		if (days == 0 && v.Due != 0) || (days != 0 && v.Due != now+days*day) || v.FeedbackAt != 0 || v.AsideOnly {
			t.Fatal(days, v)
		}
	}
	a.Topics = append(a.Topics, selfTopic{ID: "promise", User: true}, selfTopic{ID: "goal", topicFeedback: topicFeedback{Follow: true}}, selfTopic{ID: "thread", Contacted: true, Note: "旧想法", topicReview: topicReview{Checked: now}})
	if a.fade(now+29*day) || !a.fade(now+30*day) || len(a.Topics) != 3 || a.Topics[2].Note != "" || a.Topics[2].ID != "thread" {
		t.Fatal(a.Topics)
	}
	if len(a.Released) != 1 || !a.Released[0].Faded || a.Released[0].Title != "育苗" {
		t.Fatal(a.Released)
	}
	for i := range 2 {
		for n := range 6 {
			a.apply(selfThought{}, i, now+int64(n)*7*day)
		}
		if a.Topics[i].Due == 0 || a.Topics[i].FeedbackAt != 0 {
			t.Fatal(a.Topics[i])
		}
	}
	a.Limit, a.Rate = 3, 1
	if _, i := a.choose(now+50*day, ""); i != 0 {
		t.Fatal("explicit commitment lost priority", i)
	}
}

func TestSelfGoalBinding(t *testing.T) {
	ctx := context.Background()
	h := NewHandler(Options{Store: openTestStore(t), DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	realm, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_garden", Name: "园艺", Isolation: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	goal, err := h.repo.UpsertEntity(ctx, Entity{RealmID: realm.ID, Kind: "goal", Name: "育苗", Status: "active", Summary: "不得带入正文"})
	if err != nil {
		t.Fatal(err)
	}
	s := selfRequest(t, h, `{"action":"initialize","revision":0,"realm_ids":["realm_garden"]}`, 200)
	if len(s.Facts) != 1 || s.Facts[0].GoalRef == "" || s.Facts[0].Text != "育苗" {
		t.Fatal(s.Facts)
	}
	ref := s.Facts[0].GoalRef
	body := fmt.Sprintf(`{"action":"watch_goal","goal_ref":%q,"topic":"育苗","realm_id":"realm_garden","revision":1}`, ref)
	selfRequest(t, h, strings.Replace(body, "realm_garden", "realm_other", 1), 409)
	v := selfRequest(t, h, body, 200)
	if !v.Activity.Topics[0].Follow || v.Activity.Enabled {
		t.Fatal(v.Activity)
	}
	original := v.Activity.Topics[0]
	goal.Name = "移栽"
	if _, err := h.repo.UpsertEntity(ctx, goal); err != nil {
		t.Fatal(err)
	}
	s = selfRequest(t, h, "", 200)
	if len(s.Facts) != 1 || s.Facts[0].GoalRef != ref || s.Facts[0].Text != "移栽" {
		t.Fatal(s.Facts)
	}
	a := selfAttention{selfActivity: *s.Activity, Known: factKeys(v.Facts)}
	if a.relatedTopic(s.Facts, factKeys(s.Facts)) != 0 {
		t.Fatal("rename lost the watched goal")
	}
	s.Facts[0].RealmID = "realm_other"
	if a.relatedTopic(s.Facts, factKeys(s.Facts)) != -1 {
		t.Fatal("cross-realm match")
	}
	realm.Isolation = "strict"
	if _, err := h.repo.UpsertRealm(ctx, realm); err != nil {
		t.Fatal(err)
	}
	selfRequest(t, h, fmt.Sprintf(`{"action":"feedback","feedback":"correct","correction":"更正","topic_id":%q,"revision":2}`, original.ID), 409)
	if len(selfRequest(t, h, "", 200).Activity.Topics) != 0 {
		t.Fatal("revoked topic visible")
	}
}

func TestSelfFeedbackAndAside(t *testing.T) {
	ctx := context.Background()
	clock := time.Date(2026, 2, 10, 11, 0, 0, 0, time.Local)
	st := openTestStore(t)
	opts := Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return clock }, Authorizer: allowAllAuth{}}
	h := NewHandler(opts)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		body := string(raw)
		answer := "先回答园艺问题。"
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(body, "只种薄荷") || !strings.Contains(body, "follow") || strings.Contains(body, "已作废") {
				t.Error("missing correction or stale inference sent")
			}
			answer = `{"note":"私人判断","question":"是否移盆？","fact_index":1,"draft":"薄荷出苗了"}`
		case 2:
			answer = `{"answer":"好，换个话题。","on_topic":false}`
		case 3:
			if !strings.Contains(body, "on_topic") {
				t.Error("missing relevance check")
			}
			answer = "```json\n" + `{"answer":"先回答园艺问题。","on_topic":true}` + "\n```"
			for _, private := range []string{"只种薄荷", "薄荷出苗了", "私人判断", "个人画像"} {
				if strings.Contains(body, private) {
					t.Error("leaked private context", private)
				}
			}
		default:
			t.Error("extra model call")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": answer}}}})
	}))
	defer srv.Close()
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "林远"}); err != nil {
		t.Fatal(err)
	}
	s := selfRequest(t, h, `{"action":"initialize","revision":0}`, 200)
	selfRequest(t, h, fmt.Sprintf(`{"action":"enable","revision":1,"preview":%q,"daily_limit":2,"unmetered":true}`, s.Preview), 200)
	selfRequest(t, h, `{"action":"allow_messages","revision":2}`, 200)
	load := func() selfSession {
		t.Helper()
		v, err := h.repo.loadSelf(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	s = load()
	s.attention.Running = true
	topic := s.attention.apply(selfThought{Topic: "园艺", Note: "已作废", Draft: "过时草稿"}, -1, clock.Unix())
	id := topic.ID
	old := selfMessage{ID: "old", Role: "assistant", Topic: id, Title: "园艺", Body: "聊聊园艺？", Created: clock.Add(-4 * time.Hour).Unix()}
	if err := h.commitSelfMessage(ctx, &s, old, false); err != nil {
		t.Fatal(err)
	}
	feedback := func(v int, kind, msg, text string, code int) selfSession {
		t.Helper()
		return selfRequest(t, h, fmt.Sprintf(`{"action":"feedback","revision":%d,"topic_id":%q,"message_id":%q,"feedback":%q,"correction":%q}`, v, id, msg, kind, text), code)
	}
	feedback(s.Revision, "follow", "unknown", "", 409)
	feedback(s.Revision, "correct", "old", " ", 400)
	feedback(s.Revision, "correct", "old", strings.Repeat("问", 301), 400)
	updated := feedback(s.Revision, "correct", "old", "只种薄荷", 200)
	if v := updated.Activity.Topics[0]; v.Note != "" || v.Draft != "" || v.Correction != "只种薄荷" || v.Follow || load().attention.Running {
		t.Fatal(v)
	}
	feedback(s.Revision, "withdraw", "old", "", 409)
	if err := h.repo.saveSelf(ctx, &s, false); !errors.Is(err, errSelfConflict) {
		t.Fatal("late result replaced correction", err)
	}
	updated = feedback(updated.Revision, "follow", "old", "", 200)
	updated = feedback(updated.Revision, "less", "old", "", 200)
	selfRequest(t, h, fmt.Sprintf(`{"action":"rotate","revision":%d}`, updated.Revision), 200)
	h = NewHandler(opts)
	if err := h.tickSelf(ctx, clock); err != nil {
		t.Fatal(err)
	}
	s = load()
	v := s.attention.Topics[0]
	if !v.AsideOnly || !v.Follow || v.Correction != "只种薄荷" || v.Note != "私人判断" || v.Draft != "薄荷出苗了" || !strings.Contains(v.Basis, "林远") || v.Due == 0 || s.attention.Used != 1 {
		t.Fatal(v)
	}
	if sent, err := h.deliverSelf(ctx, &s, clock); sent || err != nil {
		t.Fatal("should not send standalone", err)
	}
	answer := selfMessage{Topic: id, Body: "回答"}
	h.addAside(ctx, &s, &answer, false, clock)
	h.addAside(ctx, &s, &answer, true, clock.Add(12*time.Hour))
	if answer.consumesDraft {
		t.Fatal("off-topic or quiet hours bypass")
	}
	if err := h.replySelf(ctx, &s, "old", "reply-off", "别聊园艺了，换个话题"); err != nil {
		t.Fatal(err)
	}
	s = load()
	if s.attention.Topics[0].Draft == "" {
		t.Fatal("a title alone should not consume the draft")
	}
	if err := h.replySelf(ctx, &s, "old", "reply-one", "那后来怎么样了？"); err != nil {
		t.Fatal(err)
	}
	if err := h.replySelf(ctx, &s, "old", "reply-one", "那后来怎么样了？"); err != nil {
		t.Fatal(err)
	}
	s = load()
	if calls.Load() != 3 || s.attention.Topics[0].Draft != "" {
		t.Fatal("not consumed once")
	}
	var body string
	if err := st.DB().QueryRow(`SELECT body FROM noosphere_messages WHERE reply_to='reply-one'`).Scan(&body); err != nil || body != "先回答园艺问题。\n\n顺带一提：薄荷出苗了" {
		t.Fatal(body, err)
	}
	if key, err := h.draftID(ctx, s.attention.Mailbox, &v); err != nil || key != "" {
		t.Fatal("duplicate aside", key, err)
	}
	feedback(s.Revision, "follow", "reply-one", "", 409)
	updated = feedback(s.Revision, "withdraw", "old", "", 200)
	updated = feedback(updated.Revision, "normal", "old", "", 200)
	updated = feedback(updated.Revision, "unfollow", "old", "", 200)
	if got := updated.Activity.Topics[0]; got.Correction != "" || got.AsideOnly || got.Follow || got.Note != "" || got.Draft != "" || got.Due != 0 {
		t.Fatal(got)
	}
}
