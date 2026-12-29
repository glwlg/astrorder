package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
	"github.com/coder/websocket"
)

type adoptTestAuthorizer struct{}

func (adoptTestAuthorizer) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

func acceptTestWS(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(w, r, nil)
}

func writeTestWSJSON(c *websocket.Conn, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.Write(context.Background(), websocket.MessageText, data)
}

func TestMatchURLScoreAndSkipNavigation(t *testing.T) {
	if got := matchURLScore("https://oa.corp.com/wui/index.html#/main/portal", "https://oa.corp.com/wui/index.html"); got != 3 {
		t.Fatalf("expected exact document match score 3 for SPA hash route, got %d", got)
	}
	if got := matchURLScore("https://oa.corp.com:443/dashboard", "https://oa.corp.com/"); got != 1 {
		t.Fatalf("expected same-origin match score 1 with default port normalization, got %d", got)
	}
	if got := matchURLScore("https://oa.corp.com/workflow/123", "https://oa.corp.com/workflow"); got != 2 {
		t.Fatalf("expected path-prefix match score 2, got %d", got)
	}
	if got := matchURLScore("https://mail.corp.com/inbox", "https://oa.corp.com/"); got != 0 {
		t.Fatalf("expected different host score 0, got %d", got)
	}
	if got := matchURLScore("https://oa.corp.com:8443/home", "https://oa.corp.com/home"); got != 0 {
		t.Fatalf("expected different port score 0, got %d", got)
	}

	if !shouldSkipNavigation("https://oa.corp.com/wui/index.html#/main/portal", "https://oa.corp.com") {
		t.Fatal("expected bare origin root request to skip reload on logged-in deeper path")
	}
	if !shouldSkipNavigation("https://oa.corp.com/wui/index.html#/main/portal", "https://oa.corp.com/wui/index.html") {
		t.Fatal("expected same document without fragment to skip reload and keep SPA hash state")
	}
	if shouldSkipNavigation("https://oa.corp.com/dashboard", "https://oa.corp.com/workflow/999") {
		t.Fatal("expected specific different deep path to perform navigation")
	}
	if shouldSkipNavigation("https://other.corp.com/dashboard", "https://oa.corp.com") {
		t.Fatal("expected different origin not to skip navigation")
	}
}

// newTargetAwareFakeCDP spins up a target-aware fake CDP server so each tab has
// its own window.name, URL, title, navigation counter, and close tracking.
type targetAwareFakeCDP struct {
	server    *httptest.Server
	available atomic.Bool
	mu        sync.Mutex
	pages     []PageTarget
	markers   map[string]string
	navCalls  map[string]int
	closedIDs map[string]bool
	unbound   map[string]int
	nextID    int
}

func newTargetAwareFakeCDP(t *testing.T, pages []PageTarget, markers map[string]string) *targetAwareFakeCDP {
	t.Helper()
	f := &targetAwareFakeCDP{
		markers:   make(map[string]string),
		navCalls:  make(map[string]int),
		closedIDs: make(map[string]bool),
		unbound:   make(map[string]int),
	}
	f.available.Store(true)
	for k, v := range markers {
		f.markers[k] = v
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		wsBase := strings.Replace(f.server.URL, "http://", "ws://", 1)
		_ = json.NewEncoder(w).Encode(VersionInfo{
			Browser:              "FakeEdge/135.0",
			WebSocketDebuggerURL: wsBase + "/devtools/browser",
		})
	})
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		cp := append([]PageTarget(nil), f.pages...)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(cp)
	})
	mux.HandleFunc("/json/close/", func(w http.ResponseWriter, r *http.Request) {
		tid := strings.TrimPrefix(r.URL.Path, "/json/close/")
		f.mu.Lock()
		f.closedIDs[tid] = true
		kept := make([]PageTarget, 0, len(f.pages))
		for _, p := range f.pages {
			if p.ID != tid {
				kept = append(kept, p)
			}
		}
		f.pages = kept
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Target is closing"))
	})
	mux.HandleFunc("/devtools/browser", func(w http.ResponseWriter, r *http.Request) {
		c, err := acceptTestWS(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			_, msg, err := c.Read(context.Background())
			if err != nil {
				return
			}
			var req cdpRequest
			if json.Unmarshal(msg, &req) != nil {
				continue
			}
			switch req.Method {
			case "Target.createTarget":
				f.mu.Lock()
				f.nextID++
				tid := "created-" + string(rune('0'+f.nextID))
				wsBase := strings.Replace(f.server.URL, "http://", "ws://", 1)
				f.pages = append(f.pages, PageTarget{
					ID:                   tid,
					Type:                 "page",
					Title:                "New Tab",
					URL:                  "about:blank",
					WebSocketDebuggerURL: wsBase + "/devtools/page/" + tid,
				})
				f.mu.Unlock()
				_ = writeTestWSJSON(c, map[string]any{"id": req.ID, "result": map[string]any{"targetId": tid}})
			case "Target.activateTarget":
				_ = writeTestWSJSON(c, map[string]any{"id": req.ID, "result": map[string]any{}})
			default:
				_ = writeTestWSJSON(c, map[string]any{"id": req.ID, "result": map[string]any{}})
			}
		}
	})
	mux.HandleFunc("/devtools/page/", func(w http.ResponseWriter, r *http.Request) {
		tid := strings.TrimPrefix(r.URL.Path, "/devtools/page/")
		c, err := acceptTestWS(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			_, msg, err := c.Read(context.Background())
			if err != nil {
				return
			}
			var req cdpRequest
			if json.Unmarshal(msg, &req) != nil {
				continue
			}
			var res any
			switch req.Method {
			case "Page.captureScreenshot":
				res = map[string]any{"data": fixtureShotBase64}
			case "Page.navigate":
				u, _ := req.Params["url"].(string)
				f.mu.Lock()
				f.navCalls[tid]++
				for i := range f.pages {
					if f.pages[i].ID == tid {
						f.pages[i].URL = u
						f.pages[i].Title = "Navigated: " + u
					}
				}
				f.mu.Unlock()
				res = map[string]any{"frameId": "f1"}
			case "Runtime.evaluate":
				expr, _ := req.Params["expression"].(string)
				f.mu.Lock()
				switch {
				case strings.Contains(expr, "astrorder:session-unbound"):
					if strings.HasPrefix(f.markers[tid], sessionPrefix) {
						f.markers[tid] = ""
						f.unbound[tid]++
					}
					res = map[string]any{"result": map[string]any{"value": nil}}
				case strings.Contains(expr, "window.name="):
					// Extract JSON string literal after window.name=
					start := strings.Index(expr, "window.name=") + len("window.name=")
					end := strings.Index(expr[start:], ";")
					if end > 0 {
						var val string
						if json.Unmarshal([]byte(expr[start:start+end]), &val) == nil {
							f.markers[tid] = val
						}
					}
					res = map[string]any{"result": map[string]any{"value": nil}}
				case expr == "window.name":
					res = map[string]any{"result": map[string]any{"value": f.markers[tid]}}
				case strings.Contains(expr, "location.href") || strings.Contains(expr, "document.title"):
					curURL, curTitle := "", ""
					for _, p := range f.pages {
						if p.ID == tid {
							curURL, curTitle = p.URL, p.Title
							break
						}
					}
					res = map[string]any{"result": map[string]any{"value": map[string]any{
						"ready": "complete",
						"url":   curURL,
						"title": curTitle,
						"text":  "Logged in content for " + curTitle,
					}}}
				default:
					res = map[string]any{"result": map[string]any{"value": "ok"}}
				}
				f.mu.Unlock()
			default:
				res = map[string]any{}
			}
			_ = writeTestWSJSON(c, map[string]any{"id": req.ID, "result": res})
		}
	})

	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !f.available.Load() {
			http.Error(w, "browser unavailable", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	wsBase := strings.Replace(f.server.URL, "http://", "ws://", 1) + "/devtools/page/"
	f.mu.Lock()
	for _, p := range pages {
		if p.Type == "" {
			p.Type = "page"
		}
		if p.WebSocketDebuggerURL == "" {
			p.WebSocketDebuggerURL = wsBase + p.ID
		}
		f.pages = append(f.pages, p)
	}
	f.mu.Unlock()
	t.Cleanup(f.server.Close)
	return f
}

func TestAutoAdoptMatchingUnownedTabOnOpenAndSkipReload(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "edge-settings", Title: "Settings", URL: "edge://settings"},
		{ID: "other-oa", Title: "Other Session OA", URL: "https://oa.corp.com/home"},
		{ID: "user-oa", Title: "泛微OA - 首页", URL: "https://oa.corp.com/wui/index.html#/main/portal"},
		{ID: "user-mail", Title: "Webmail", URL: "https://mail.corp.com/inbox"},
	}, map[string]string{
		"other-oa": SessionMarker("agent-other::sess-other"),
	})

	m := NewSessionManager(fake.server.URL, true)
	ctx := context.Background()

	res, snap, err := m.ExecuteAction(ctx, fixtureSessionKey, "open", "", map[string]any{
		"url": "https://oa.corp.com",
	})
	if err != nil {
		t.Fatalf("open failed: %v", err)
	}
	if snap == nil || snap.TargetID != "user-oa" {
		t.Fatalf("expected to adopt user-oa, got target=%v", snap)
	}
	if res["adopted"] != true {
		t.Fatalf("expected adopted=true in action result, got %v", res)
	}
	if res["skipped_navigation"] != true {
		t.Fatalf("expected skipped_navigation=true to preserve SPA login state, got %v", res)
	}
	if snap.URL != "https://oa.corp.com/wui/index.html#/main/portal" {
		t.Fatalf("expected adopted URL preserved, got %s", snap.URL)
	}

	fake.mu.Lock()
	navCount := fake.navCalls["user-oa"]
	otherMarker := fake.markers["other-oa"]
	userMarker := fake.markers["user-oa"]
	fake.mu.Unlock()
	if navCount != 0 {
		t.Fatalf("expected 0 Page.navigate calls on adopted logged-in tab, got %d", navCount)
	}
	if otherMarker != SessionMarker("agent-other::sess-other") {
		t.Fatalf("must never overwrite another session's tab marker: %q", otherMarker)
	}
	if userMarker != SessionMarker(fixtureSessionKey) {
		t.Fatalf("expected adopted tab tagged with current session marker, got %q", userMarker)
	}
	if len(snap.Tabs) != 1 || !snap.Tabs[0].Adopted {
		t.Fatalf("expected adopted flag on owned tab list, got %+v", snap.Tabs)
	}
}

func TestAutoAdoptNavigatesToDeepPathInAdoptedTab(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "user-oa", Title: "OA Home", URL: "https://oa.corp.com/home"},
	}, nil)

	m := NewSessionManager(fake.server.URL, true)
	res, snap, err := m.ExecuteAction(context.Background(), fixtureSessionKey, "open", "", map[string]any{
		"url": "https://oa.corp.com/workflow/12345",
	})
	if err != nil {
		t.Fatalf("open failed: %v", err)
	}
	if snap.TargetID != "user-oa" || res["adopted"] != true {
		t.Fatalf("expected adoption of user-oa, got res=%v snap=%+v", res, snap)
	}
	if _, skipped := res["skipped_navigation"]; skipped {
		t.Fatalf("expected navigation to specific deep path, got skipped_navigation in %v", res)
	}
	fake.mu.Lock()
	navCount := fake.navCalls["user-oa"]
	pageCount := len(fake.pages)
	fake.mu.Unlock()
	if navCount != 1 {
		t.Fatalf("expected 1 Page.navigate call on adopted tab, got %d", navCount)
	}
	if pageCount != 1 {
		t.Fatalf("expected no new tab created, got %d pages", pageCount)
	}
}

func TestNewTabAndNoAdoptSkipAutoAdoption(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "user-oa", Title: "OA Home", URL: "https://oa.corp.com/home"},
	}, nil)

	m := NewSessionManager(fake.server.URL, true)
	ctx := context.Background()

	res1, snap1, err := m.ExecuteAction(ctx, fixtureSessionKey, "open", "", map[string]any{
		"url":      "https://oa.corp.com",
		"no_adopt": true,
	})
	if err != nil {
		t.Fatalf("open with no_adopt failed: %v", err)
	}
	if snap1.TargetID == "user-oa" || res1["adopted"] == true {
		t.Fatalf("no_adopt must not adopt user-oa: res=%v target=%s", res1, snap1.TargetID)
	}

	res2, snap2, err := m.ExecuteAction(ctx, fixtureSessionKey, "open", "", map[string]any{
		"url":     "https://oa.corp.com",
		"new_tab": true,
	})
	if err != nil {
		t.Fatalf("open with new_tab failed: %v", err)
	}
	if snap2.TargetID == "user-oa" || res2["adopted"] == true {
		t.Fatalf("new_tab must not adopt user-oa: res=%v target=%s", res2, snap2.TargetID)
	}

	unowned, err := m.ListUnownedTabs(ctx)
	if err != nil || len(unowned) != 1 || unowned[0].ID != "user-oa" {
		t.Fatalf("expected user-oa to remain unowned, got %+v err=%v", unowned, err)
	}
}

func TestListUnownedAdoptAndDetachPreserveUserTab(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "blank-1", Title: "Blank", URL: "about:blank"},
		{ID: "edge-ext", Title: "Ext", URL: "chrome-extension://abc/popup.html"},
		{ID: "other-owned", Title: "Other", URL: "https://other.test/a"},
		{ID: "user-sso", Title: "SSO Portal", URL: "https://sso.corp.com/app#/home"},
	}, map[string]string{
		"other-owned": SessionMarker("agent-2::sess-2"),
	})

	m := NewSessionManager(fake.server.URL, true)
	ctx := context.Background()

	// 1. tabs action lists unowned_tabs cleanly excluding internal & other-session tabs
	tabsRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "tabs", "", map[string]any{})
	if err != nil {
		t.Fatalf("tabs action failed: %v", err)
	}
	unowned, _ := tabsRes["unowned_tabs"].([]Tab)
	if len(unowned) != 1 || unowned[0].ID != "user-sso" {
		t.Fatalf("expected only user-sso in unowned_tabs, got %+v", unowned)
	}

	// 2. Explicit adopt_tab adopts without reloading
	adoptRes, adoptSnap, err := m.ExecuteAction(ctx, fixtureSessionKey, "adopt_tab", "user-sso", map[string]any{})
	if err != nil {
		t.Fatalf("adopt_tab failed: %v", err)
	}
	if adoptSnap.TargetID != "user-sso" || adoptRes["adopted"] != true || adoptRes["skipped_navigation"] != true {
		t.Fatalf("unexpected adopt result: res=%v snap=%+v", adoptRes, adoptSnap)
	}

	// 3. Subsequent open to bare origin root on an already-adopted tab ALSO skips reload
	openRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "open", "", map[string]any{"url": "https://sso.corp.com"})
	if err != nil {
		t.Fatalf("subsequent open failed: %v", err)
	}
	if openRes["skipped_navigation"] != true {
		t.Fatalf("expected subsequent open on adopted tab root to skip reload, got %v", openRes)
	}
	fake.mu.Lock()
	navCalls := fake.navCalls["user-sso"]
	fake.mu.Unlock()
	if navCalls != 0 {
		t.Fatalf("expected 0 Page.navigate calls across adopt + root open, got %d", navCalls)
	}

	// 4. Attempting to adopt another session's tab fails
	if _, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "adopt_tab", "other-owned", map[string]any{}); err == nil {
		t.Fatal("expected error adopting another session's tab")
	}

	// 5. Detach releases ownership without closing the browser tab
	detachRes, detachSnap, err := m.ExecuteAction(ctx, fixtureSessionKey, "detach_tab", "user-sso", map[string]any{})
	if err != nil {
		t.Fatalf("detach_tab failed: %v", err)
	}
	if detachRes["ok"] != true || len(detachSnap.Tabs) != 0 {
		t.Fatalf("unexpected detach result: res=%v snap=%+v", detachRes, detachSnap)
	}
	fake.mu.Lock()
	wasClosed := fake.closedIDs["user-sso"]
	markerAfter := fake.markers["user-sso"]
	unboundCount := fake.unbound["user-sso"]
	fake.mu.Unlock()
	if wasClosed {
		t.Fatal("detach_tab must NOT close the user's browser tab")
	}
	if markerAfter != "" || unboundCount != 1 {
		t.Fatalf("expected window.name cleared and session-unbound fired, marker=%q unbound=%d", markerAfter, unboundCount)
	}

	// 6. Detached tab reappears as unowned
	unownedAfter, err := m.ListUnownedTabs(ctx)
	if err != nil || len(unownedAfter) != 1 || unownedAfter[0].ID != "user-sso" {
		t.Fatalf("expected detached tab to reappear in unowned list, got %+v err=%v", unownedAfter, err)
	}
}

func TestCloseSessionDetachesAdoptedTabsAndClosesCreatedTabs(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "user-oa", Title: "OA", URL: "https://oa.corp.com/dashboard"},
	}, nil)

	m := NewSessionManager(fake.server.URL, true)
	ctx := context.Background()

	if _, err := m.AdoptTab(ctx, fixtureSessionKey, "user-oa"); err != nil {
		t.Fatalf("AdoptTab failed: %v", err)
	}
	createdSnap, err := m.NewTab(ctx, fixtureSessionKey, "https://docs.example.com")
	if err != nil {
		t.Fatalf("NewTab failed: %v", err)
	}
	createdID := createdSnap.TargetID

	if err := m.CloseSession(ctx, fixtureSessionKey); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}

	fake.mu.Lock()
	adoptedClosed := fake.closedIDs["user-oa"]
	createdClosed := fake.closedIDs[createdID]
	adoptedMarker := fake.markers["user-oa"]
	fake.mu.Unlock()
	if adoptedClosed {
		t.Fatal("CloseSession must NOT close user-opened adopted tab")
	}
	if adoptedMarker != "" {
		t.Fatalf("CloseSession must clear window.name marker on adopted tab, got %q", adoptedMarker)
	}
	if !createdClosed {
		t.Fatalf("CloseSession should still close Astrorder-created tab %s", createdID)
	}
}

func TestConcurrentAdoptRaceOnlyOneSessionWins(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "shared-oa", Title: "OA", URL: "https://oa.corp.com/home"},
	}, nil)

	m := NewSessionManager(fake.server.URL, true)
	ctx := context.Background()

	var wg sync.WaitGroup
	var wins atomic.Int32
	for _, sk := range []string{"agent::s1", "agent::s2", "agent::s3"} {
		wg.Add(1)
		go func(sessionKey string) {
			defer wg.Done()
			if _, err := m.AdoptTab(ctx, sessionKey, "shared-oa"); err == nil {
				wins.Add(1)
			}
		}(sk)
	}
	wg.Wait()

	if wins.Load() != 1 {
		t.Fatalf("expected strictly 1 concurrent AdoptTab winner, got %d", wins.Load())
	}
}

func TestRunExternalBrowserTaskAutoAdoptsAndRespectsReset(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "user-oa", Title: "OA Portal", URL: "https://oa.corp.com/wui/index.html#/main"},
	}, nil)

	m := NewSessionManager(fake.server.URL, true)
	var seenTarget string
	m.engineRunner = func(_ context.Context, req engineRequest) (engineResult, error) {
		seenTarget = req.TargetID
		return engineResult{OK: true, Status: "done", TargetID: req.TargetID, Answer: "ok"}, nil
	}

	st := newEngineStore(t)
	res, err := m.RunExternalBrowserTask(context.Background(), BrowserTaskRequest{
		URL: "https://oa.corp.com", Goal: "check pending items", SessionKey: fixtureSessionKey,
	}, st)
	if err != nil {
		t.Fatalf("RunExternalBrowserTask failed: %v", err)
	}
	if seenTarget != "user-oa" || !res.Adopted || !res.Resumed {
		t.Fatalf("expected browser.run to adopt user-oa, got target=%s res=%+v", seenTarget, res)
	}
	fake.mu.Lock()
	navCount := fake.navCalls["user-oa"]
	fake.mu.Unlock()
	if navCount != 0 {
		t.Fatalf("expected 0 Page.navigate calls when browser.run adopts logged-in root, got %d", navCount)
	}

	// Reset: true must detach user-oa (keeping it open!) and open a fresh tab
	resReset, err := m.RunExternalBrowserTask(context.Background(), BrowserTaskRequest{
		URL: "https://oa.corp.com", Goal: "fresh run", Reset: true, SessionKey: fixtureSessionKey,
	}, st)
	if err != nil {
		t.Fatalf("RunExternalBrowserTask reset failed: %v", err)
	}
	if seenTarget == "user-oa" || resReset.Adopted || resReset.Resumed {
		t.Fatalf("expected reset run to create fresh tab without adopting user-oa, got target=%s res=%+v", seenTarget, resReset)
	}
	fake.mu.Lock()
	userClosed := fake.closedIDs["user-oa"]
	fake.mu.Unlock()
	if userClosed {
		t.Fatal("reset run must not close the user's previously adopted tab")
	}
}

func TestPersistedAdoptedTargetsSurviveRestart(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "user-oa", Title: "OA", URL: "https://oa.corp.com/home"},
	}, nil)

	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	m1 := NewSessionManager(fake.server.URL, true)
	m1.SetStore(st)
	if _, err := m1.AdoptTab(context.Background(), fixtureSessionKey, "user-oa"); err != nil {
		t.Fatalf("AdoptTab failed: %v", err)
	}

	// Simulate app restart with fresh manager reading persisted preference
	m2 := NewSessionManager(fake.server.URL, true)
	m2.SetStore(st)

	tabs, err := m2.ListTabs(context.Background(), fixtureSessionKey)
	if err != nil || len(tabs.Tabs) != 1 || !tabs.Tabs[0].Adopted {
		t.Fatalf("expected adopted status restored after restart, got %+v err=%v", tabs, err)
	}

	if err := m2.CloseSession(context.Background(), fixtureSessionKey); err != nil {
		t.Fatalf("CloseSession after restart failed: %v", err)
	}
	fake.mu.Lock()
	closed := fake.closedIDs["user-oa"]
	fake.mu.Unlock()
	if closed {
		t.Fatal("adopted tab must still be detached rather than closed after restart")
	}
}

func TestHTTPAdoptUnownedAndDetachEndpoints(t *testing.T) {
	fake := newTargetAwareFakeCDP(t, []PageTarget{
		{ID: "user-oa", Title: "OA Portal", URL: "https://oa.corp.com/dashboard"},
	}, nil)

	handler, err := NewHandler(Options{
		CDPURL:     fake.server.URL,
		NoAutoExec: true,
		Authorizer: adoptTestAuthorizer{},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. GET /api/v1/browser/tabs/unowned
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browser/tabs/unowned", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("unowned status=%d body=%s", rec.Code, rec.Body.String())
	}
	var unownedBody struct {
		Tabs []Tab `json:"tabs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &unownedBody); err != nil || len(unownedBody.Tabs) != 1 || unownedBody.Tabs[0].ID != "user-oa" {
		t.Fatalf("unexpected unowned body: %s err=%v", rec.Body.String(), err)
	}

	// 2. POST /api/v1/browser/tabs/adopt
	body, _ := json.Marshal(map[string]string{"agent_id": "agent-1", "session_id": "session-1", "target_id": "user-oa"})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/browser/tabs/adopt", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("adopt status=%d body=%s", rec.Code, rec.Body.String())
	}
	var adoptSnap Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &adoptSnap); err != nil || adoptSnap.TargetID != "user-oa" || !adoptSnap.Adopted {
		t.Fatalf("unexpected adopt snapshot: %+v err=%v", adoptSnap, err)
	}

	// 3. POST /api/v1/browser/tabs/detach
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/browser/tabs/detach", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("detach status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detachSnap Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &detachSnap); err != nil || len(detachSnap.Tabs) != 0 {
		t.Fatalf("unexpected detach snapshot: %+v err=%v", detachSnap, err)
	}
}
