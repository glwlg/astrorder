package noosphere

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/store"
)

type inboxEvents struct{ items []store.Event }

func (e *inboxEvents) Publish(context.Context, string, map[string]any) error {
	return fmt.Errorf("unexpected non-transactional event")
}
func (e *inboxEvents) PublishCommitted(items []store.Event) { e.items = append(e.items, items...) }

func TestSelfMessagesDeliveryReplayReadReply(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	clock := time.Date(2026, 3, 10, 21, 55, 0, 0, time.Local)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), `"max_tokens"`) || strings.Contains(string(raw), `"max_completion_tokens"`) {
			t.Error("reply overrode the provider output limit")
		}
		if strings.Contains(string(raw), "不应流出") || !strings.Contains(string(raw), "想聊哪件事") || !strings.Contains(string(raw), "聊园艺") {
			t.Error("reply must contain only visible topic messages")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"聊聊花园吧"}}]}`)
	}))
	defer srv.Close()
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}); err != nil {
		t.Fatal(err)
	}
	events := &inboxEvents{}
	opts := Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return clock }, Publisher: events, Authorizer: allowAllAuth{}}
	h := NewHandler(opts)
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "不应流出"}); err != nil {
		t.Fatal(err)
	}
	s := selfRequest(t, h, `{"action":"initialize","revision":0}`, 200)
	s = selfRequest(t, h, fmt.Sprintf(`{"action":"enable","revision":1,"daily_limit":3,"unmetered":true,"preview":%q}`, s.Preview), 200)
	if s.Activity.Messaging {
		t.Fatal("auto-enabled messages")
	}
	selfRequest(t, h, `{"action":"allow_messages","revision":2}`, 200)
	load := func() selfSession {
		t.Helper()
		s, err := h.repo.loadSelf(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	candidate := func(title string) {
		t.Helper()
		s := load()
		s.attention.Trigger = "心绪"
		s.attention.apply(selfThought{Topic: title, Note: "不应流出", Draft: "想聊哪件事？"}, -1, clock.Unix())
		if err := h.repo.saveSelf(ctx, &s, false); err != nil {
			t.Fatal(err)
		}
	}
	request := func(path, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, BasePath+"/self/messages"+path, strings.NewReader(body)))
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	tick := func() {
		t.Helper()
		if err := h.tickSelf(ctx, clock); err != nil {
			t.Fatal(err)
		}
	}
	candidate("花园")
	clock = clock.Add(6 * time.Minute)
	tick()
	clock = clock.Add(10 * time.Hour)
	h.SetSelfVoiceActive(func() bool { return true })
	tick()
	if len(events.items) != 0 {
		t.Fatal("DND ignored")
	}
	h.SetSelfVoiceActive(func() bool { return false })
	if _, err := st.DB().Exec(`CREATE TRIGGER reject_self BEFORE INSERT ON events WHEN NEW.type='noosphere.message.created' BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if err := h.tickSelf(ctx, clock); err == nil || len(events.items) != 0 || load().attention.Topics[0].Draft == "" {
		t.Fatal("event failure consumed draft")
	}
	if _, err := st.DB().Exec(`DROP TRIGGER reject_self`); err != nil {
		t.Fatal(err)
	}
	tick()
	tick()
	if len(events.items) != 1 || len(events.items[0].Data) != 1 || events.items[0].Cursor <= 0 {
		t.Fatalf("bad event %+v", events.items)
	}
	id := events.items[0].Data["message_id"].(string)
	if payload := request("?summary=1", "", 200); strings.Contains(payload, "想聊") || !strings.Contains(payload, `"unread":1`) {
		t.Fatal(payload)
	}
	h = NewHandler(opts)
	if payload := request("", "", 200); strings.Contains(payload, "不应流出") || !strings.Contains(payload, "想聊哪件事") {
		t.Fatal(payload)
	}
	for range 2 {
		request("/read", fmt.Sprintf(`{"id":%q}`, id), 200)
	}
	if len(events.items) != 2 || !strings.Contains(request("?summary=1", "", 200), `"unread":0`) {
		t.Fatal(events.items)
	}
	candidate("花园")
	clock = clock.Add(3 * time.Hour)
	tick()
	if len(events.items) != 2 {
		t.Fatal("same evidence sent twice")
	}
	selfRequest(t, h, fmt.Sprintf(`{"action":"rotate","revision":%d}`, load().Revision), 200)
	body := fmt.Sprintf(`{"id":"12345678-1234-1234","reply_to":%q,"text":"聊园艺"}`, id)
	request("/reply", body, 200)
	request("/reply", body, 200)
	request("/reply", strings.Replace(body, "聊园艺", "不同的指令", 1), 409)
	request("/reply", strings.Replace(body, "聊园艺\"", `聊园艺","realm_id":"realm_work"`, 1), 400)
	var list struct {
		Items  []selfMessage `json:"items"`
		Unread int           `json:"unread"`
	}
	if err := json.Unmarshal([]byte(request("", "", 200)), &list); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || len(list.Items) != 3 || list.Items[0].Body != "聊聊花园吧" || list.Items[1].ReplyTo != id || list.Unread != 1 {
		t.Fatal(calls.Load(), list)
	}
	if !strings.Contains(request("?topic_id="+list.Items[1].Topic, "", 200), "聊聊花园吧") || strings.Contains(request("?topic_id=not-this-topic", "", 200), "聊聊花园吧") {
		t.Fatal("topic filter ignored")
	}
	request("?before=bad", "", 400)
	page := request(fmt.Sprintf("?topic_id=%s&before=%d", list.Items[1].Topic, list.Items[1].Cursor), "", 200)
	if strings.Contains(page, "聊聊花园吧") || !strings.Contains(page, "想聊哪件事") {
		t.Fatal("wrong history boundary", page)
	}
	feedback := fmt.Sprintf(`{"action":"continue","revision":%d,"topic_id":%q,"message_id":%q}`, load().Revision, list.Items[1].Topic, list.Items[1].ID)
	selfRequest(t, h, feedback, 200)
	if updated := load().attention.Topics[0]; updated.Due != clock.Unix() || !strings.Contains(updated.Note, "聊园艺") {
		t.Fatal(updated)
	}
	_, replayed, err := st.ReplayEvents(ctx, 0)
	if err != nil || len(replayed) != 4 {
		t.Fatal(err, replayed)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT (SELECT count(*) FROM messages)+(SELECT count(*) FROM sessions)+(SELECT count(*) FROM session_notifications)`).Scan(&n); err != nil || n != 0 {
		t.Fatal("polluted regular chat", n, err)
	}
}

func TestSelfMessagesRealmRotationAndRevocation(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	ws := "/home/fixture/.astrorder/noosphere-realms/garden"
	realm, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_garden", Slug: "garden", Name: "园艺", Isolation: "shared", ManagedWorkspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	selfRequest(t, h, `{"revision":0,"action":"initialize","realm_ids":["realm_garden"]}`, 200)
	selfRequest(t, h, `{"revision":1,"action":"remember","realm_id":"realm_garden","topic":"育苗","hours":1}`, 200)
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.attention.Mailbox = "testbox"
	s.attention.Enabled = true
	message := selfMessage{ID: "garden-message", Role: "assistant", Body: "花园里如何育苗？", Realm: realm.ID, Topic: s.attention.Topics[0].ID, Title: "育苗", Created: time.Now().Unix()}
	if err := h.commitSelfMessage(ctx, &s, message, false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, store.PrefPluginsEnabled, map[string]any{PluginID: true, AvatarPluginID: true}, true); err != nil {
		t.Fatal(err)
	}
	setBinding := func(key string) {
		t.Helper()
		if err := st.SetPreference(ctx, "concierge:settings", map[string]any{"active_realm_id": "realm_work", "realm_session_keys": map[string]string{realm.ID: key, "realm_work": "a::work"}}, true); err != nil {
			t.Fatal(err)
		}
	}
	setBinding("a::missing")
	calls := 0
	h.SetSelfSubmit(func(_ context.Context, p map[string]any) (map[string]any, error) {
		calls++
		if p["session_id"] != "rotated" || !strings.Contains(p["text"].(string), message.Body) {
			t.Fatal(p)
		}
		return map[string]any{"state": "accepted"}, nil
	})
	if err := h.replySelf(ctx, &s, message.ID, "req", "继续"); err != errSelfConflict {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"agent_id": "a", "id": "rotated", "workspace": ws, "status": "idle", "title": "园艺", "updated_at": "2026-01-02T09:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	setBinding("a::rotated")
	if _, err := st.UpdateSession(ctx, "a", "rotated", map[string]any{"archived": true}); err != nil {
		t.Fatal(err)
	}
	if err := h.replySelf(ctx, &s, message.ID, "req", "继续"); err != errSelfConflict || calls != 0 {
		t.Fatal("archived session used", err)
	}
	if _, err := st.UpdateSession(ctx, "a", "rotated", map[string]any{"archived": false}); err != nil {
		t.Fatal(err)
	}
	if err := h.replySelf(ctx, &s, message.ID, "req", "继续"); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	realm.Isolation = "strict"
	if _, err := h.repo.UpsertRealm(ctx, realm); err != nil {
		t.Fatal(err)
	}
	if latest, err := h.messageScope(ctx); err != nil || latest.attention.Mailbox != "" {
		t.Fatal("revoked scope visible", err)
	}
}

func TestOverviewStatsIncludesSelfSignalsWithoutPrivateText(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 17, 9, 30, 0, 0, time.Local)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }})
	rev := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev, Realms: []string{}}); err != nil {
		t.Fatal(err)
	}
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.attention.Mailbox = "box_overview"
	s.attention.Topics = []selfTopic{
		{ID: "t1", Title: "绝密私人标题", Draft: "绝密草稿正文", Checked: 1797471003},
		{ID: "t2", Title: "普通想法", Checked: 1797470000},
	}
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx,
		`INSERT INTO noosphere_messages(id, mailbox, topic_id, realm_id, title, body, role, reply_to, origin, created_at, read_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		"msg_1", "box_overview", "t1", "", "绝密消息标题", "绝密消息正文", "assistant", "", "proactive", now.Unix(), 0,
	); err != nil {
		t.Fatal(err)
	}

	raw, _, err := h.buildOverviewJSON(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"绝密私人标题", "绝密草稿正文", "绝密消息标题", "绝密消息正文"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("overview leaked private self content: %s", secret)
		}
	}
	var resp OverviewResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Stats.UnreadSelfMessages != 1 || resp.Stats.SelfDraftCount != 1 || resp.Stats.SelfLatestThoughtAt != 1797471003 {
		t.Fatalf("unexpected self overview stats: %+v", resp.Stats)
	}
}
