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

func TestSelfPrivateAgent(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 2, 10, 10, 0, 0, 0, time.Local)
	opts := Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }, Authorizer: allowAllAuth{}}
	h := NewHandler(opts)
	var calls atomic.Int32
	started, stopped := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		for _, bad := range []string{"never-send", "other-topic", "forbidden-source", `"tools"`} {
			if strings.Contains(string(raw), bad) {
				t.Errorf("unexpected data: %s", bad)
			}
		}
		var payload struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(raw, &payload) != nil || len(payload.Messages) != 2 {
			t.Error("bad request")
			return
		}
		input := payload.Messages[1].Content
		var result string
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(payload.Messages[0].Content, "私人 Agent") || !strings.Contains(input, "价差") {
				t.Error("missing capability or topic")
			}
			result = `{"tool":{"name":"formula","program":"x-y","input":"122,100"}}`
		case 2:
			if !strings.Contains(input, `"result":"22"`) {
				t.Error("no measured result")
			}
			result = `{"work":{"kind":"source","program":"forbidden-source","method":"算得差额22","limits":"只验证该样例"},"draft":"不能自动转发","revisit_hours":1}`
		case 3:
			result = `{"tool":{"name":"latest"}}`
		case 4:
			if !strings.Contains(input, `"limits":"只验证该样例"`) {
				t.Error("missing verified book")
			}
			result = `{"note":"复核完成","draft":"不发工具结果","revisit_hours":1}`
		case 5:
			if strings.Contains(payload.Messages[0].Content, "工具申请") {
				t.Error("offered another step with insufficient budget")
			}
			result = `{"tool":{"name":"latest"}}`
		case 6:
			close(started)
			select {
			case <-req.Context().Done():
				close(stopped)
			case <-time.After(4 * time.Second):
				t.Error("private call not cancelled")
			}
			return
		default:
			t.Error("extra call")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": result}}}})
	}))
	defer srv.Close()
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_price", Name: "报价", Isolation: "shared"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "never-send"}); err != nil {
		t.Fatal(err)
	}
	view := func() selfSession { t.Helper(); return selfRequest(t, h, "", 200) }
	action := func(body string, status int) selfSession {
		t.Helper()
		return selfRequest(t, h, fmt.Sprintf(`{"revision":%d,`, view().Revision)+body+"}", status)
	}
	enable := func() {
		t.Helper()
		action(fmt.Sprintf(`"action":"enable","unmetered":true,"preview":%q,"daily_limit":5`, view().Preview), 200)
		action(`"action":"allow_study"`, 200)
	}
	action(`"action":"initialize","realm_ids":["realm_price"]`, 200)
	enable()
	s := action(`"action":"remember","realm_id":"realm_price","topic":"价差","hours":1`, 200)
	id := s.Activity.Topics[0].ID
	cmd := func(name string) string { return fmt.Sprintf(`"action":%q,"topic_id":%q`, name, id) }
	action(cmd("allow_agent"), 400)
	action(cmd("research")+`,"page":"https://go.dev/doc/"`, 200)
	action(cmd("allow_agent"), 400)
	action(cmd("research"), 200)
	action(`"action":"allow_experiments"`, 200)
	action(cmd("allow_agent"), 200)
	tick := func() {
		t.Helper()
		if err := h.tickSelf(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	tick()
	s = view()
	if len(s.Books) != 1 || s.Activity.Used != 2 || len(s.Activity.Runs) != 1 || s.Activity.Topics[0].Draft != "" {
		t.Fatalf("unexpected result %+v", s.Activity)
	}
	first := s.Activity.Runs[0]
	if first.Tool != "formula" || first.State != "completed" || first.Requests != 2 || first.Generation != 1 {
		t.Fatal(first)
	}
	// Selection is host-owned. A different topic cannot address this file.
	stored, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.repo.selfSources(ctx, &stored); err != nil {
		t.Fatal(err)
	}
	if doc, err := h.repo.latestStudy(&stored, selfTopic{ID: "other-topic"}); err != nil || doc["method"] != "" {
		t.Fatal(doc, err)
	}
	action(`"action":"rotate"`, 200)
	h = NewHandler(opts)
	now = now.Add(time.Hour)
	tick()
	s = view()
	if s.Activity.Used != 4 || s.Activity.Topics[0].Note != "复核完成" || s.Activity.Topics[0].Draft != "" || len(s.Activity.Runs) != 2 {
		t.Fatal(s.Activity)
	}
	last := s.Activity.Runs[0]
	if last.Generation != 2 || last.Tool != "latest" || first.ID == last.ID || first.Session == "" || first.Session != last.Session {
		t.Fatal(last)
	}
	// Without a new fact P5 backs off a day; explicitly revisit today.
	action(`"action":"remember","realm_id":"realm_price","topic":"价差","hours":1`, 200)
	now = now.Add(time.Hour)
	tick()
	s = view()
	if calls.Load() != 5 || s.Activity.Used != 5 || s.Activity.Enabled || s.Activity.Runs[0].State != "failed" {
		t.Fatal(s.Activity)
	}
	now = now.AddDate(0, 0, 1)
	enable()
	action(cmd("research"), 200)
	beforeRun := action(cmd("allow_agent"), 200)
	finished := make(chan error, 1)
	go func() { h.selfMu.Lock(); defer h.selfMu.Unlock(); finished <- h.tickSelf(ctx, now) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("private run did not start")
	}
	s = view()
	if s.Activity.Runs[0].State != "running" {
		t.Fatal(s.Activity)
	}
	// Exercise the broker with a real active grant. Experiments were not
	// re-enabled after the previous stop, and no path argument is valid.
	live, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.repo.selfModel(ctx, &live); !ok {
		t.Fatal("model binding missing")
	}
	for _, bad := range []privateCall{
		{Name: "exec", Program: "ignored"}, {Name: "latest", Input: "../other"},
		{Name: "formula", Program: "x+1", Input: "2"}, {Name: "extract", Program: ".", Input: "x"},
	} {
		if _, err := h.privateStep(ctx, &live, 0, bad); !errors.Is(err, errPrivateTool) {
			t.Fatal(bad, err)
		}
	}
	action(cmd("stop_agent")+fmt.Sprintf(`,"agent_session":%q`, first.Session), 409)
	selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"stop_agent","topic_id":%q,"agent_session":%q}`, beforeRun.Revision, id, beforeRun.Activity.Topics[0].AgentSession), 200)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("request still running")
	}
	if err := <-finished; err != nil && !errors.Is(err, errSelfConflict) {
		t.Fatal(err)
	}
	if _, err := h.privateStep(ctx, &live, 0, privateCall{Name: "latest"}); !errors.Is(err, errSelfConflict) {
		t.Fatal("late read after revocation", err)
	}
	s = view()
	if s.Activity.Topics[0].AgentSession != "" || s.Activity.Runs[0].State != "cancelled" || s.Activity.Used != 1 || calls.Load() != 6 {
		t.Fatal(s.Activity)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT (SELECT count(*) FROM sessions)+(SELECT count(*) FROM messages)+(SELECT count(*) FROM session_schedules)+(SELECT count(*) FROM noosphere_messages)`).Scan(&n); err != nil || n != 0 {
		t.Fatal("private state escaped", n, err)
	}
	data, _ := json.Marshal(s.Activity.Runs)
	if strings.Contains(string(data), "122,100") || strings.Contains(string(data), "算得差额") {
		t.Fatal("audit contains private content")
	}
}

func TestSelfPrivateAgentRealmRecallIsolation(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 2, 10, 10, 0, 0, 0, time.Local)
	opts := Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }, Authorizer: allowAllAuth{}}
	h := NewHandler(opts)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		for _, bad := range []string{"绝密私域报价", "高敏密码报价"} {
			if strings.Contains(string(raw), bad) {
				t.Errorf("cross-realm or sensitive data leaked: %s", bad)
			}
		}
		var result string
		switch calls.Add(1) {
		case 1:
			result = `{"tool":{"name":"recall","input":"报价"}}`
		case 2:
			body := string(raw)
			if !strings.Contains(body, "主线报价优先") || !strings.Contains(body, "报价评审") || !strings.Contains(body, "供应商甲") {
				t.Errorf("missing expected same-realm recall hits in observation: %s", body)
			}
			result = `{"note":"已核实本域记忆与历史决定，主线报价优先","revisit_hours":24}`
		default:
			t.Errorf("unexpected extra call %d", calls.Load())
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": result}}}})
	}))
	defer srv.Close()

	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_ops", Name: "项目运营", Isolation: "shared"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_secret", Name: "私密", Isolation: "strict"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AddMemory(ctx, Memory{RealmID: "realm_ops", Kind: "insight", Title: "主线报价优先", Content: "备线另报，主线优先交付"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.AddMemory(ctx, Memory{RealmID: "realm_secret", Kind: "insight", Title: "绝密私域报价", Content: "不应跨界暴露"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.CreateDecision(ctx, CreateDecisionRequest{RealmID: "realm_ops", Title: "报价评审", Verdict: "先核主线再签备线"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertEntity(ctx, Entity{RealmID: "realm_ops", Kind: "org", Name: "供应商甲", Summary: "主线报价稳定"}); err != nil {
		t.Fatal(err)
	}

	view := func() selfSession { t.Helper(); return selfRequest(t, h, "", 200) }
	action := func(body string, status int) selfSession {
		t.Helper()
		return selfRequest(t, h, fmt.Sprintf(`{"revision":%d,`, view().Revision)+body+"}", status)
	}
	action(`"action":"initialize","realm_ids":["realm_ops"]`, 200)
	action(fmt.Sprintf(`"action":"enable","unmetered":true,"preview":%q,"daily_limit":4`, view().Preview), 200)
	action(`"action":"allow_study"`, 200)
	s := action(`"action":"remember","realm_id":"realm_ops","topic":"报价核对","hours":1`, 200)
	id := s.Activity.Topics[0].ID
	action(fmt.Sprintf(`"action":"research","topic_id":%q`, id), 200)
	action(fmt.Sprintf(`"action":"allow_agent","topic_id":%q`, id), 200)

	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatal(err)
	}
	s = view()
	if calls.Load() != 2 || s.Activity.Used != 2 || len(s.Activity.Runs) != 1 || s.Activity.Runs[0].Tool != "recall" || s.Activity.Runs[0].State != "completed" {
		t.Fatalf("unexpected recall run state: calls=%d activity=%+v", calls.Load(), s.Activity)
	}
	if !strings.Contains(s.Activity.Topics[0].Note, "主线报价优先") {
		t.Fatalf("expected grounded note, got %q", s.Activity.Topics[0].Note)
	}
	// Global topic (empty RealmID) must not use recall.
	if _, err := h.repo.recallRealmFacts(ctx, &s, selfTopic{ID: "g", RealmID: ""}, "报价"); !errors.Is(err, errPrivateTool) {
		t.Fatalf("expected errPrivateTool for global topic recall, got %v", err)
	}
}
