package noosphere

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
)

func selfRequest(t *testing.T, h *Handler, body string, status int) selfSession {
	t.Helper()
	method := http.MethodPatch
	if body == "" {
		method = http.MethodGet
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, BasePath+"/self", strings.NewReader(body)))
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
	}
	var s selfSession
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSelfChamberPrivateLifecycle(t *testing.T) {
	st, dir := openTestStore(t), t.TempDir()
	ctx := context.Background()
	opts := Options{Store: st, DataDir: dir, Authorizer: allowAllAuth{}}
	h := NewHandler(opts)
	if s := selfRequest(t, h, "", 200); s.Generation != 0 || len(s.Facts) != 0 {
		t.Fatal(s)
	}
	root := filepath.Join(dir, "noosphere-self")
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("GET provisioned workspace")
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "林远"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertPrinciple(ctx, Principle{Active: true, Statement: "先看依据"}); err != nil {
		t.Fatal(err)
	}
	realm, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_garden", Name: "园艺", Isolation: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Memory{
		{RealmID: realm.ID, Kind: "decision", Title: "开始育苗", Content: "不要传递正文"},
		{RealmID: realm.ID, Kind: "decision", Title: "很久之前", Content: "旧", OccurredAt: "2000-01-01"},
		{RealmID: "realm_life", Kind: "decision", Title: "私有决定", Content: "私有"},
	} {
		if _, err := h.repo.AddMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetPreference(ctx, "concierge:settings", map[string]any{"active_realm_id": "realm_life", "steward_session_key": "a::old"}, true); err != nil {
		t.Fatal(err)
	}
	selfRequest(t, h, `{"action":"initialize","revision":0,"realm_ids":["realm_life"]}`, 409)
	selfRequest(t, h, `{"action":"initialize","revision":0,"workspace":"/"}`, 400)
	selfRequest(t, h, `{"action":"initialize"}`, 400)
	selfRequest(t, h, `{"action":"initialize","revision":0} {}`, 400)
	const init = `{"action":"initialize","revision":0,"realm_ids":["realm_garden"]}`
	s := selfRequest(t, h, init, 200)
	if s.Generation != 1 || s.Revision != 1 || len(s.Facts) != 3 || s.Facts[2].Text != "开始育苗" || len(s.Sources) != 1 {
		t.Fatalf("bad facts: %+v", s)
	}
	selfRequest(t, h, init, 409)
	for _, name := range []string{"AGENTS.md", "study", "runs"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	selfRequest(t, h, `{"action":"pause","revision":1}`, 200)
	h = NewHandler(opts)
	if s = selfRequest(t, h, "", 200); !s.Paused || s.Revision != 2 {
		t.Fatal(s)
	}
	selfRequest(t, h, `{"action":"reflect","revision":2,"preview":"invalid"}`, 400)
	selfRequest(t, h, `{"action":"resume","revision":2}`, 200)
	if s = selfRequest(t, h, `{"action":"rotate","revision":3}`, 200); s.Generation != 2 || s.Paused {
		t.Fatal(s)
	}
	realm.Isolation = "strict"
	if _, err = h.repo.UpsertRealm(ctx, realm); err != nil {
		t.Fatal(err)
	}
	if s = selfRequest(t, h, "", 200); !s.Stale || len(s.Facts) != 2 || s.Preview != "" {
		t.Fatal(s)
	}
	selfRequest(t, h, `{"action":"rotate","revision":4}`, 409)
	if s = selfRequest(t, h, `{"action":"refresh","revision":4}`, 200); s.Stale || len(s.Realms) > 0 {
		t.Fatal(s)
	}
	pref, err := st.GetPreference(ctx, "concierge:settings")
	if err != nil || pref.Value.(map[string]any)["steward_session_key"] != "a::old" {
		t.Fatal(pref, err)
	}
	for _, table := range []string{"sessions", "session_schedules", "messages", "events"} {
		var count int
		if err := st.DB().QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s: %d %v", table, count, err)
		}
	}
}

func TestSelfTrialModelResponses(t *testing.T) {
	const answer = `{"understanding":"热爱园艺","question":""}`
	cases := []struct{ finish, content, want string }{
		{"length", "", "上游截断"},
		{"stop", "", "空正文"},
		{"stop", answer + answer, "JSON"},
		{"stop", "```json\n{\"understanding\":\"\",\"question\":\"\",\"tool\":{}}\n```", "JSON"},
		{"stop", `{"understanding":"热爱园艺"}`, "字段"},
		{"stop", "```JSON\r\n" + answer + "\r\n```", ""},
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body map[string]any
		if json.NewDecoder(req.Body).Decode(&body) != nil || body["reasoning_effort"] != "medium" {
			t.Error("trial changed the selected reasoning effort")
		}
		for _, key := range []string{"max_tokens", "max_completion_tokens"} {
			if _, set := body[key]; set {
				t.Errorf("trial must omit %s", key)
			}
		}
		i := int(calls.Add(1)) - 1
		if i >= len(cases) {
			t.Error("unexpected retry")
			return
		}
		v := cases[i]
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": v.finish, "message": map[string]string{"content": v.content, "reasoning_content": "private-marker"}}}})
	}))
	defer srv.Close()
	st := openTestStore(t)
	ctx := context.Background()
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if deadline, ok := req.Context().Deadline(); !ok || time.Until(deadline) < 2*time.Minute {
			t.Error("trial cut short by an inner timeout")
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), HTTPClient: client, Authorizer: allowAllAuth{}})
	_, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{DefaultReasoning: "medium", DefaultProviderID: "local", DefaultModel: "group/flash", Providers: []aiprovider.Provider{{ID: "local", Name: "测试", Protocol: "openai", Enabled: true, Models: []string{"group/flash"}, BaseURL: srv.URL + "/v1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "测试角色"}); err != nil {
		t.Fatal(err)
	}
	s := selfRequest(t, h, `{"action":"initialize","revision":0}`, 200)
	for i, v := range cases {
		body := fmt.Sprintf(`{"action":"reflect","revision":%d,"preview":%q}`, s.Revision, s.Preview)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("PATCH", BasePath+"/self", strings.NewReader(body)))
		s = selfRequest(t, h, "", 200)
		if int(calls.Load()) != i+1 || strings.Contains(w.Body.String(), "private-marker") {
			t.Fatal("retry or leaked reasoning")
		}
		if v.want != "" {
			if w.Code != 502 || !strings.Contains(w.Body.String(), v.want) || s.Reflection != nil {
				t.Errorf("case %d: %d %s", i, w.Code, w.Body.String())
			}
		} else if w.Code != 200 || s.Reflection == nil || s.Reflection.Understanding != "热爱园艺" {
			t.Fatal("fenced result lost", w.Code)
		}
	}
}

func TestSelfChamberManualTurn(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "林远") || strings.Contains(string(body), `"tools"`) {
			t.Error("wrong model context")
		}
		if calls.Add(1) == 2 {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{\"understanding\":\"尚待核实\",\"question\":\"\"}"}}]}`)
	}))
	defer srv.Close()
	defer close(release)
	cfg := aiprovider.Config{DefaultProviderID: "local", DefaultModel: "small", Providers: []aiprovider.Provider{{ID: "local", Name: "本地", Protocol: "openai", Enabled: true, Models: []string{"small"}, BaseURL: srv.URL + "/v1"}}}
	if _, err := aiprovider.SaveConfig(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "林远"}); err != nil {
		t.Fatal(err)
	}
	s := selfRequest(t, h, `{"action":"initialize","revision":0}`, 200)
	if s.Preview == "" || calls.Load() != 0 {
		t.Fatal(s)
	}
	selfRequest(t, h, `{"action":"reflect","revision":1,"preview":"wrong"}`, 409)
	body := fmt.Sprintf(`{"action":"reflect","revision":1,"preview":%q}`, s.Preview)
	deny := false
	cfg.Providers[0].SensitiveSafe = &deny
	if _, err := aiprovider.SaveConfig(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	selfRequest(t, h, body, 409)
	if view := selfRequest(t, h, "", 200); view.Preview != "" || calls.Load() != 0 {
		t.Fatal("revoked provider should be unavailable")
	}
	cfg.Providers[0].SensitiveSafe = nil
	if _, err := aiprovider.SaveConfig(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	s = selfRequest(t, h, body, 200)
	selfRequest(t, h, body, 409)
	if s.Reflection == nil || s.Reflection.Understanding != "尚待核实" || calls.Load() != 1 {
		t.Fatal(s)
	}
	if s = selfRequest(t, h, `{"action":"rotate","revision":3}`, 200); s.Reflection == nil || s.Generation != 2 {
		t.Fatal(s)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "林远", Tagline: "新的资料"}); err != nil {
		t.Fatal(err)
	}
	if s = selfRequest(t, h, "", 200); s.Reflection != nil || !s.Stale {
		t.Fatal(s)
	}
	s = selfRequest(t, h, `{"action":"refresh","revision":4}`, 200)
	rev := s.Revision
	done := make(chan error, 1)
	go func() { done <- h.updateSelf(ctx, selfAction{Action: "reflect", Revision: &rev, Preview: s.Preview}) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("turn not started")
	}
	selfRequest(t, h, `{"action":"pause","revision":5}`, 200)
	select {
	case err := <-done:
		if !errors.Is(err, errSelfConflict) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("manual trial not cancelled")
	}
	if got := selfRequest(t, h, "", 200); !got.Paused || got.Reflection != nil || calls.Load() != 2 {
		t.Fatal(got)
	}
}

func TestSelfChamberRejectUnmanagedWorkspace(t *testing.T) {
	dir := t.TempDir()
	h := NewHandler(Options{Store: openTestStore(t), DataDir: dir, Authorizer: allowAllAuth{}})
	root := filepath.Join(dir, "noosphere-self")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	selfRequest(t, h, `{"action":"initialize","revision":0}`, 500)
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), root); err != nil {
		t.Skip(err)
	}
	selfRequest(t, h, `{"action":"initialize","revision":0}`, 500)
	if s := selfRequest(t, h, "", 200); s.Generation != 0 {
		t.Fatal(s)
	}
}

func TestSelfEnabledStaysFreshWhenAuthorizedMemoriesGrow(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{\"understanding\":\"持续演进中\",\"question\":\"\"}"}}]}`)
	}))
	defer srv.Close()

	cfg := aiprovider.Config{
		DefaultProviderID: "local",
		DefaultModel:      "small",
		Providers: []aiprovider.Provider{{
			ID:       "local",
			Name:     "本地",
			Protocol: "openai",
			Enabled:  true,
			Models:   []string{"small"},
			BaseURL:  srv.URL + "/v1",
		}},
	}
	if _, err := aiprovider.SaveConfig(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "测试本人"}); err != nil {
		t.Fatal(err)
	}
	realm, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_garden", Name: "园艺生活", Isolation: "shared"})
	if err != nil {
		t.Fatal(err)
	}

	s := selfRequest(t, h, `{"action":"initialize","revision":0,"realm_ids":["realm_garden"]}`, 200)
	s = selfRequest(t, h, fmt.Sprintf(`{"action":"enable","revision":%d,"preview":%q,"daily_limit":6,"unmetered":true}`, s.Revision, s.Preview), 200)
	if s.Stale || s.Activity == nil || !s.Activity.Enabled {
		t.Fatalf("expected enabled and fresh: %+v", s)
	}

	// Daily normal usage adds a new decision memory inside the authorized realm.
	if _, err := h.repo.Capture(ctx, CaptureRequest{
		RealmID: realm.ID,
		Kind:    "decision",
		Title:   "周末整理阳台绿植",
		Content: "新增一条日常决定",
	}); err != nil {
		t.Fatal(err)
	}
	// Must stay fresh (Stale=false) and immediately reflect the new fact without requiring "重新认识".
	s = selfRequest(t, h, "", 200)
	if s.Stale {
		t.Fatalf("expected enabled chamber to stay fresh when authorized memories grow, got stale=true")
	}
	foundNew := false
	for _, f := range s.Facts {
		if strings.Contains(f.Text, "周末整理阳台绿植") {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("expected new memory fact visible immediately, got %+v", s.Facts)
	}

	// Security invariant: revoking realm isolation to strict MUST still trigger Stale=true.
	realm.Isolation = "strict"
	if _, err := h.repo.UpsertRealm(ctx, realm); err != nil {
		t.Fatal(err)
	}
	s = selfRequest(t, h, "", 200)
	if !s.Stale {
		t.Fatalf("expected scope revocation to mark chamber stale")
	}
}
