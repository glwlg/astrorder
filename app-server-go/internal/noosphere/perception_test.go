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
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

func TestSelfPerceptionDebounce(t *testing.T) {
	s := selfSession{Signals: []selfSignal{{Ref: "a", Version: "1"}, {Ref: "b", Version: "1"}}}
	s.attention.Senses = []string{"todos"}
	s.observe(1, true)
	s.Signals[0].Version, s.Signals[1].Version = "2", "2"
	s.observe(100, false)
	s.Signals[0].Version = "3"
	if s.observe(699, false) != nil {
		t.Fatal("early")
	}
	if next := s.observe(700, false); next == nil || next.Ref != "b" {
		t.Fatal("unrelated churn delayed a stable signal")
	} else {
		s.selectSignal(next)
	}
	s.Signals[0].closed = true
	if s.observe(1400, false) != nil {
		t.Fatal("closed todo retriggered")
	}
	s.Signals[0].closed = false
	s.Signals[0].Version = "4"
	s.attention.Muted = []string{"a"}
	s.observe(1500, false)
	if s.observe(2200, false) != nil {
		t.Fatal("released source resurfaced")
	}
}

func TestSelfPerception(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 2, 2, 10, 0, 0, 0, time.Local)
	st := openTestStore(t)
	opts := Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }, Authorizer: allowAllAuth{}}
	h := NewHandler(opts)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "禁止") || strings.Contains(string(raw), "春季例会") || !strings.Contains(string(raw), "种子采购") || !strings.Contains(string(raw), "感知") {
			t.Error("wrong projection or other realm sent")
		}
		if calls.Add(1) == 2 {
			if err := settingsapi.DeleteTodo(ctx, st, "seed"); err != nil {
				t.Error(err)
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{\"topic\":\"种子\",\"note\":\"核对日期\",\"draft\":\"采购时间变化\"}"}}]}`)
	}))
	defer srv.Close()
	_, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}})
	check(err)
	_, err = h.repo.SaveIdentity(ctx, Identity{OwnerName: "禁止跨域"})
	check(err)
	rm, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_garden", Name: "园艺", Isolation: "shared", ProjectNames: []string{"苗圃", "敏感园", "重名"}})
	check(err)
	_, err = h.repo.UpsertRealm(ctx, Realm{ID: "realm_private", Name: "私密", Isolation: "strict", ProjectNames: []string{"重名"}})
	check(err)
	for _, p := range []string{"苗圃", "敏感园", "重名"} {
		_, err := st.UpsertProject(ctx, map[string]any{"source_id": "codex", "project_id": p, "workspace": "/tmp/" + p, "project_name": p, "updated_at": now.Format(time.RFC3339)})
		check(err)
	}
	gov := store.DefaultProjectGovernanceConfig()
	gov.ProjectSensitivity["project:codex\x00敏感园"] = "high"
	_, err = st.SaveProjectGovernance(ctx, gov)
	check(err)
	for i := range 2 {
		_, err := st.UpsertSession(ctx, map[string]any{"agent_id": "codex", "id": fmt.Sprintf("s%d", i), "ephemeral": i == 1, "workspace": "/tmp/苗圃", "project_id": "苗圃", "title": "禁止会话标题", "status": "idle", "updated_at": now.Format(time.RFC3339)})
		check(err)
	}
	check(st.SetPreference(ctx, meetings.PrefMeetingsRecords, []meetings.MeetingRecord{
		{ID: "m", Title: "春季例会", ProjectKey: "苗圃", Completed: new(true), MeetingDate: "2026-02-01", Decisions: []string{"禁止决议正文"}, Transcript: "禁止录音", ActionItems: []meetings.MeetingActionItem{{Status: "open"}, {Status: "open", TrackInInbox: new(false)}}},
		{ID: "draft", Title: "禁止草稿", ProjectKey: "苗圃", Completed: new(false), MeetingDate: "2026-02-01"},
	}, true))
	_, err = h.repo.AddMemory(ctx, Memory{RealmID: rm.ID, Kind: "event", Title: "移栽", Content: "禁止日程正文", ScheduledDate: "2026-02-04"})
	check(err)
	check(st.SetPreference(ctx, store.PrefPluginsEnabled, map[string]any{
		PluginID:           true,
		"gitlab-ci-viewer": true,
	}, true))
	var mounts []ToolMount
	var packs []PreFlightPack
	for _, connector := range []string{"web_sentinel", "gitlab_ci", "workspace_watch"} {
		mounts = append(mounts, ToolMount{ID: connector, Enabled: true, RealmID: rm.ID, ResourceID: "rule", ConnectorID: connector})
		pack := PreFlightPack{ID: connector, SourceEventID: "evt", MountID: connector, ConnectorID: connector, ResourceID: "rule", RealmID: rm.ID, AutonomyLevel: "L2", CreatedAt: now.Format(time.RFC3339), Status: "pending", DetailBody: "禁止页面详情", Title: "禁止网页标题"}
		if connector == "web_sentinel" {
			pack.AutonomyLevel = "L3"
		}
		packs = append(packs, pack, pack)
	}
	check(st.SetPreference(ctx, PrefToolMounts, mounts, true))
	check(st.SetPreference(ctx, PrefPreFlightPacks, packs, true))
	todos := func(due string) {
		t.Helper()
		check(st.SetPreference(ctx, "office:todos", []settingsapi.OfficeTodoItem{
			{ID: "seed", ProjectKey: "苗圃", Text: "种子采购", Note: "禁止备注", DueDate: due, Status: "open"},
			{ID: "private", ProjectKey: "敏感园", Text: "禁止高敏"}, {ID: "ambiguous", ProjectKey: "重名", Text: "禁止歧义"}, {ID: "unlinked", Text: "禁止未绑定"},
		}, true))
	}
	todos("2026-02-03")
	s := selfRequest(t, h, `{"revision":0,"action":"initialize","realm_ids":["realm_garden"]}`, 200)
	if len(s.Signals) != 0 {
		t.Fatal("implicit access")
	}
	selfRequest(t, h, `{"revision":1,"action":"refresh","realm_ids":["realm_garden"],"senses":["messages"]}`, 400)
	s = selfRequest(t, h, `{"revision":1,"action":"refresh","realm_ids":["realm_garden"],"senses":["projects","todos","calendar","meetings","tools"]}`, 200)
	raw, _ := json.Marshal(s.Signals)
	if len(s.Signals) != 7 || strings.Contains(string(raw), "禁止") || !strings.Contains(string(raw), "idle 1") || !strings.Contains(string(raw), "未完行动项 1") {
		t.Fatalf("projection: %s", raw)
	}
	view := func() selfSession { return selfRequest(t, h, "", 200) }
	enable := func(s selfSession, code int) {
		t.Helper()
		selfRequest(t, h, fmt.Sprintf(`{"action":"enable","revision":2,"preview":%q,"daily_limit":4,"unmetered":true}`, s.Preview), code)
	}
	todos("2026-02-04")
	enable(s, 409)
	enable(view(), 200)
	tick := func(minutes int) {
		t.Helper()
		now = now.Add(time.Duration(minutes) * time.Minute)
		check(h.tickSelf(ctx, now))
	}
	tick(0)
	tick(11)
	todos("2026-02-05")
	tick(1)
	todos("2026-02-06")
	tick(9)
	tick(9)
	if calls.Load() != 0 {
		t.Fatal("backfill or insufficient quiet time")
	}
	h = NewHandler(opts)
	tick(1)
	tick(1)
	s = view()
	if calls.Load() != 1 || len(s.Activity.Topics) != 1 || s.Activity.Used != 1 {
		t.Fatalf("%d %+v", calls.Load(), s.Activity)
	}
	v := s.Activity.Topics[0]
	if v.RealmID != rm.ID || v.SignalRef == "" || !strings.Contains(v.Basis, "02-06") || v.Draft == "" {
		t.Fatal(v)
	}
	todos("2026-02-07")
	tick(46)
	if view().Activity.Topics[0].Draft != "" {
		t.Fatal("outdated draft still eligible")
	}
	tick(10)
	if got := view(); calls.Load() != 2 || got.Activity.Used != 2 || got.Activity.Topics[0].Note != "" {
		t.Fatal("deleted source accepted", calls.Load(), got.Activity)
	}
	check(st.SetPreference(ctx, PrefToolMounts, []ToolMount{}, true))
	s = view()
	if len(s.Signals) != 3 {
		t.Fatal(s.Signals)
	}
	s = selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"remember","topic":"保留","hours":1}`, s.Revision), 200)
	selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"set_senses","senses":["calendar"],"realm_ids":["realm_private"]}`, s.Revision), 409)
	s = selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"set_senses","senses":["calendar"],"realm_ids":["realm_garden"]}`, s.Revision), 200)
	if s.Activity.Enabled || len(s.Signals) != 1 || s.Signals[0].Source != "日程" || len(s.Activity.Topics) != 1 {
		t.Fatal(s.Activity)
	}
	s = selfRequest(t, h, fmt.Sprintf(`{"revision":%d,"action":"set_senses","senses":[]}`, s.Revision), 200)
	if s.Activity.Enabled || len(s.Signals) != 0 || len(s.Activity.Topics) != 1 || s.Activity.Topics[0].Title != "保留" {
		t.Fatal("revocation incomplete")
	}
}
