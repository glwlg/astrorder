package noosphere

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func waitCond(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", msg)
}

// NS-07: loadOverview runs companion RPCs concurrently under bounded concurrency rather than
// 10 sequential RPCs inside a single 15s deadline.
func TestLoadOverviewRunsConcurrentlyWithinBudget(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(120 * time.Millisecond)
		inFlight.Add(-1)

		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/overview"):
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK: true,
				Realms: []api.NoosphereRealm{
					{ID: "realm_work", Name: "工作"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/self/unread"):
			_ = json.NewEncoder(w).Encode(map[string]any{"unread": 2})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, PageCallbacks{})

	start := time.Now()
	page.loadOverview("realm_work")
	waitCond(t, 4*time.Second, func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return !page.loadingOverview && len(page.overview.Realms) == 1
	}, "loadOverview completion")
	elapsed := time.Since(start)

	if maxInFlight.Load() < 2 {
		t.Fatalf("expected concurrent fan-out in loadOverview (maxInFlight >= 2), got %d", maxInFlight.Load())
	}
	// 10 sequential 120ms calls would take >= 1200ms; bounded 4-way concurrency finishes in ~360-550ms.
	if elapsed > 1050*time.Millisecond {
		t.Fatalf("loadOverview took %v (too slow; expected bounded parallel fan-out)", elapsed)
	}
}

// NS-08: Panoramic CRUD preserves activeRealmID="", universal principles keep RealmID="",
// knowledge edits keep Status="stale", realm switch clears capsulePreview, online deleteEntity
// clears constSelectedID, and runDream refreshes overview.
func TestNoospherePanoramicCRUDUniversalPrincipleAndStateSync(t *testing.T) {
	var (
		mu                sync.Mutex
		overviewRealmsReq []string
		savedPrinciple    *api.NoospherePrinciple
		savedKnowledge    *api.NoosphereKnowledgeItem
		dreamRan          bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/overview"):
			mu.Lock()
			overviewRealmsReq = append(overviewRealmsReq, r.URL.Query().Get("realm_id"))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:            true,
				ActiveRealmID: r.URL.Query().Get("realm_id"),
				Realms: []api.NoosphereRealm{
					{ID: "realm_work", Name: "工作"},
					{ID: "realm_life", Name: "生活"},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/principles"):
			var pr api.NoospherePrinciple
			_ = json.NewDecoder(r.Body).Decode(&pr)
			mu.Lock()
			cp := pr
			savedPrinciple = &cp
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "principle": pr})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/knowledge"):
			var kn api.NoosphereKnowledgeItem
			_ = json.NewDecoder(r.Body).Decode(&kn)
			mu.Lock()
			cp := kn
			savedKnowledge = &cp
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "item": kn})
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/entities/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dream/run"):
			mu.Lock()
			dreamRan = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":  true,
				"run": api.NoosphereDreamRun{ID: "dream-1", RealmID: "realm_work", CreatedProposals: 2, BriefingWarmed: true},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Noosphere.ActiveRealmID = "" // Panoramic mode (全域)
	})
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, PageCallbacks{})

	// 1. Panoramic CRUD: editing a single-realm principle MUST reload overview with realm_id=""
	page.upsertPrinciple(api.NoospherePrinciple{
		ID:         "pri-1",
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "单域红线",
		Statement:  "内容",
		Confidence: 0.72,
		Active:     false,
	})
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(overviewRealmsReq) >= 1
	}, "overview reload after upsertPrinciple")
	mu.Lock()
	gotReloadRealm := overviewRealmsReq[len(overviewRealmsReq)-1]
	mu.Unlock()
	if gotReloadRealm != "" {
		t.Fatalf("panoramic CRUD degraded view to single realm %q, want \"\"", gotReloadRealm)
	}

	// Wait for step 1's overview reload & consume its pending form clear before step 2.
	waitCond(t, 3*time.Second, func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return !page.loadingOverview && page.clearPrincipleForm
	}, "step 1 async settle")
	page.consumePendingUIUpdates()

	// 2. Editing a universal principle (RealmID == "") while viewing realm_work MUST keep RealmID == "" & original Confidence/Active
	st.Update(func(s *state.State) { s.Noosphere.ActiveRealmID = "realm_work" })
	origUni := api.NoospherePrinciple{
		ID:         "pri-uni",
		RealmID:    "",
		Category:   "value",
		Title:      "通用准则",
		Statement:  "原正文",
		Confidence: 0.77,
		Active:     false,
	}
	page.mu.Lock()
	page.loadedRealmOverview = "realm:realm_work"
	page.loadedRealmCodex = "realm:realm_work"
	page.initialConciergeDone = true
	page.overview.Realms = []api.NoosphereRealm{{ID: "realm_work", Name: "工作"}, {ID: "realm_life", Name: "生活"}}
	page.overview.Principles = []api.NoospherePrinciple{origUni}
	page.knowledge = []api.NoosphereKnowledgeItem{{
		ID:        "kn-stale",
		RealmID:   "realm_work",
		Kind:      "experience",
		Title:     "旧排障经验",
		L0Summary: "摘要",
		Body:      "正文",
		Status:    "stale",
	}}
	page.capsulePreview = &api.NoosphereCapsuleResponse{OK: true, Text: "机密工作域胶囊内容"}
	page.mu.Unlock()

	page.SetTab(state.NoosphereTabCodex)
	page.showAddPrinciple = true
	page.editPrincipleID = origUni.ID
	cpPri := origUni
	page.editPrincipleOrig = &cpPri
	page.prScopeUniversal = true
	page.prCategoryBuf = "value"
	page.setTextVal(sigPrTitle, "通用准则-已更新")
	page.setTextVal(sigPrStatement, "更新后正文")

	tt := ui.NewTester(func() {
		page.View()
	}, 1280, 2200)
	t.Cleanup(tt.Close)
	tt.Frame()
	if err := tt.Click("更新准则"); err != nil {
		t.Fatalf("click 更新准则: %v", err)
	}
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return savedPrinciple != nil && savedPrinciple.ID == "pri-uni"
	}, "saved universal principle")
	mu.Lock()
	sp := *savedPrinciple
	mu.Unlock()
	if sp.RealmID != "" || sp.Confidence != 0.77 || sp.Active != false {
		t.Fatalf("universal principle downgraded or reset on edit: %+v", sp)
	}

	// Wait for upsertPrinciple's reload to finish before step 3 so it doesn't race with form flags.
	waitCond(t, 3*time.Second, func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return !page.loadingOverview && (page.clearPrincipleForm || !page.showAddPrinciple)
	}, "step 2 async settle")
	page.consumePendingUIUpdates()

	// 3. Editing stale L2 knowledge MUST preserve Status="stale"
	page.showAddKnowledge = true
	page.editKnowledgeID = "kn-stale"
	origKn := page.knowledge[0]
	page.editKnowledgeOrig = &origKn
	page.knKindBuf = "experience"
	page.setTextVal(sigKnTitle, "旧排障经验-修订")
	page.setTextVal(sigKnSummary, "新摘要")
	page.setTextVal(sigKnContent, "新正文")
	tt.Frame()
	if err := tt.Click("保存经验"); err != nil {
		t.Fatalf("click 保存经验: %v", err)
	}
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return savedKnowledge != nil && savedKnowledge.ID == "kn-stale"
	}, "saved knowledge")
	mu.Lock()
	sk := *savedKnowledge
	mu.Unlock()
	if sk.Status != "stale" {
		t.Fatalf("knowledge edit reset Status to %q, want \"stale\"", sk.Status)
	}

	// 4. Switching realm immediately clears stale capsulePreview
	page.selectRealm("realm_life")
	page.mu.RLock()
	capAfterSwitch := page.capsulePreview
	page.mu.RUnlock()
	if capAfterSwitch != nil {
		t.Fatalf("expected capsulePreview cleared on realm switch, got %+v", capAfterSwitch)
	}

	// 5. Online deleteEntity clears constSelectedID safely via consumePendingUIUpdates
	page.constSelectedID = "ent-del-1"
	page.constInspectorOpen = true
	page.deleteEntity("ent-del-1", "realm_life")
	waitCond(t, 3*time.Second, func() bool {
		page.mu.RLock()
		defer page.mu.RUnlock()
		return page.pendingClearSelectEntID == "ent-del-1"
	}, "pendingClearSelectEntID set")
	page.consumePendingUIUpdates()
	if page.constSelectedID != "" || page.constInspectorOpen {
		t.Fatalf("expected constSelectedID cleared after online deleteEntity, got id=%q open=%v", page.constSelectedID, page.constInspectorOpen)
	}

	// 6. runDream refreshes overview upon completion
	mu.Lock()
	beforeDreamReloads := len(overviewRealmsReq)
	mu.Unlock()
	page.runDream("realm_work")
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return dreamRan && len(overviewRealmsReq) > beforeDreamReloads
	}, "overview reload after runDream")
}

// NS-09: Long AI timeout >= 120s AND core memory/proposal lists provide pagination ("加载更多"/"展开全部").
func TestNoosphereLongAITimeoutAndPagination(t *testing.T) {
	ctx, cancel := aiLongCtx()
	defer cancel()
	dl, ok := ctx.Deadline()
	if !ok || time.Until(dl) < 115*time.Second {
		t.Fatalf("expected aiLongCtx deadline >= 120s, got remaining=%v", time.Until(dl))
	}
	if preFlightCreateTimeout < 120*time.Second || preFlightActTimeout < 120*time.Second || preFlightReevaluateTimeout < 120*time.Second {
		t.Fatalf("expected all PreFlight timeouts >= 120s, got create=%v act=%v reeval=%v", preFlightCreateTimeout, preFlightActTimeout, preFlightReevaluateTimeout)
	}

	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabCodex)
	page := NewPage(st, nil, PageCallbacks{})
	mems := make([]api.NoosphereMemory, 0, 18)
	for i := 1; i <= 18; i++ {
		mems = append(mems, api.NoosphereMemory{
			ID:      fmt.Sprintf("mem-%02d", i),
			RealmID: "realm_work",
			Kind:    "insight",
			Title:   fmt.Sprintf("记忆条目-%02d", i),
			Content: "内容",
		})
	}
	page.mu.Lock()
	page.overview.Memories = mems
	page.mu.Unlock()

	tt := ui.NewTester(func() { page.View() }, 1280, 2600)
	t.Cleanup(tt.Close)
	tt.Frame()
	if tt.HasText("记忆条目-15") {
		t.Fatalf("expected initial memory list capped at 12 before Load More")
	}
	if !tt.HasText("加载更多（剩余 6 条）") {
		t.Fatalf("expected Load More button for remaining 6 memories, texts=%v", tt.Texts())
	}
	if err := tt.Click("加载更多（剩余 6 条）"); err != nil {
		t.Fatalf("click load more memories: %v", err)
	}
	tt.Frame()
	if !tt.HasText("记忆条目-18") {
		t.Fatalf("expected 18th memory visible after clicking Load More")
	}
}

// NS-05 (UI) + NS-14 (Panoramic Self Relation Realm Selection):
// Verify Pulse proposal editor passes non-empty title/summary overrides and Constellation
// panoramic mode resolves target realm & realm-specific Self entity cleanly.
func TestNoosphereProposalOverridesUIAndPanoramicSelfRelation(t *testing.T) {
	var (
		mu              sync.Mutex
		gotPropOverride map[string]any
		gotRel          *api.NoosphereRelation
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/proposals/") && strings.HasSuffix(r.URL.Path, "/resolve"):
			var body struct {
				Action    string         `json:"action"`
				Overrides map[string]any `json:"overrides"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotPropOverride = body.Overrides
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"proposal": api.NoosphereProposal{
					ID:     "prop-1",
					Status: "accepted",
					Title:  "修正后标题",
				},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/overview"):
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK: true,
				Realms: []api.NoosphereRealm{
					{ID: "realm_work", Name: "工作"},
					{ID: "realm_life", Name: "生活"},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/relations"):
			var rel api.NoosphereRelation
			_ = json.NewDecoder(r.Body).Decode(&rel)
			mu.Lock()
			cp := rel
			gotRel = &cp
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "relation": rel})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []any{}})
		}
	}))
	defer srv.Close()

	// 1. NS-05: Pulse proposal editor submits title & summary overrides
	st := state.NewStore()
	st.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
	st.Update(func(s *state.State) { s.Noosphere.ActiveRealmID = "realm_work" })
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, PageCallbacks{})
	page.mu.Lock()
	page.loadedRealmOverview = "realm:realm_work"
	page.initialConciergeDone = true
	page.overview.Realms = []api.NoosphereRealm{
		{ID: "realm_work", Name: "工作"},
		{ID: "realm_life", Name: "生活"},
	}
	page.overview.Proposals = []api.NoosphereProposal{
		{ID: "prop-1", RealmID: "realm_work", Kind: "principle", Status: "pending", Title: "旧标题", Summary: "旧正文"},
	}
	page.mu.Unlock()

	page.editPropID = "prop-1"
	page.setTextVal(sigEditPropTitle, "修正后标题")
	page.setTextVal(sigEditPropSummary, "修正后原则正文")

	tt := ui.NewTester(func() { page.View() }, 1280, 1800)
	t.Cleanup(tt.Close)
	tt.Frame()
	if err := tt.Click("保存并收入识海"); err != nil {
		t.Fatalf("click 保存并收入识海: %v", err)
	}
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		sent := gotPropOverride != nil
		mu.Unlock()
		if !sent {
			return false
		}
		page.mu.Lock()
		settled := page.overviewSeq.Load() > 0 && !page.loadingOverview
		page.mu.Unlock()
		return settled
	}, "proposal resolve overrides sent and overview settled")
	mu.Lock()
	if gotPropOverride["title"] != "修正后标题" || gotPropOverride["summary"] != "修正后原则正文" {
		mu.Unlock()
		t.Fatalf("unexpected proposal overrides: %+v", gotPropOverride)
	}
	mu.Unlock()

	// 2. NS-14: Panoramic constellation relation between consolidated Self and realm_life entity
	//    infers target realm "realm_life" and maps Self endpoint to realm_life's Self entity ID!
	st.Update(func(s *state.State) { s.Noosphere.ActiveRealmID = "" })
	page.realmUserChosen = true
	page.SetTab(state.NoosphereTabConstellation)
	page.mu.Lock()
	page.loadedRealmOverview = "realm:"
	page.overview.Entities = []api.NoosphereEntity{
		{ID: "self-work", RealmID: "realm_work", Kind: "person", Name: "我", IsSelf: true, Importance: 5},
		{ID: "self-life", RealmID: "realm_life", Kind: "person", Name: "我", IsSelf: true, Importance: 5},
		{ID: "ent-family", RealmID: "realm_life", Kind: "person", Name: "家人", Importance: 4},
	}
	page.mu.Unlock()
	page.showAddRelation = true
	page.newRelFromID = "self-work" // consolidated primary Self ID
	page.newRelToID = "ent-family"
	page.setTextVal(sigNewRelLabel, "陪伴")

	tt.Frame()
	if !tt.HasText("归属域: 生活") {
		t.Fatalf("expected panoramic relation bar to infer target realm 生活, texts=%v", tt.Texts())
	}
	if err := tt.Click("建立连线"); err != nil {
		t.Fatalf("click 建立连线: %v", err)
	}
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return gotRel != nil
	}, "panoramic relation submitted")
	mu.Lock()
	rel := *gotRel
	mu.Unlock()
	if rel.RealmID != "realm_life" || rel.FromID != "self-life" || rel.ToID != "ent-family" {
		t.Fatalf("expected panoramic Self relation resolved to realm_life/self-life->ent-family, got %+v", rel)
	}
}

// NS-13 + NS-14: GlanceBar respects AvatarEnabled gate; PreFlight empty status matches "pending" filter;
// HandleEvent refreshes active tab (including self chamber) + overview.
func TestNoosphereAvatarGatePreFlightFilterAndSSERefresh(t *testing.T) {
	// 1. GlanceBar Avatar gate (NS-13)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Noosphere.ChatHomeActive = true
		s.Noosphere.ActiveRealmID = "realm_work"
		s.Noosphere.Glance.Realms = []api.NoosphereRealm{{ID: "realm_work", Name: "工作"}}
		s.EnabledPlugins["workspace-noosphere-avatar"] = false
	})
	bar := NewGlanceBar(st, nil, nil)
	ttBar := ui.NewTester(func() { bar.View() }, 1100, 120)
	t.Cleanup(ttBar.Close)
	ttBar.Frame()
	if ttBar.HasText("化身") {
		t.Fatalf("GlanceBar MUST hide Avatar button when workspace-noosphere-avatar is disabled")
	}
	st.SetPluginEnabled("workspace-noosphere-avatar", true)
	ttBar.Frame()
	if !ttBar.HasText("化身") {
		t.Fatalf("GlanceBar should render Avatar button when workspace-noosphere-avatar is enabled")
	}

	// 2. PreFlight empty status consistency under "pending" filter (NS-14)
	stPF := state.NewStore()
	stPF.Navigate(state.RouteNoosphere, state.NoosphereTabPreFlight)
	pagePF := NewPage(stPF, nil, PageCallbacks{})
	pagePF.pfStatusFilter = "pending"
	pagePF.mu.Lock()
	pagePF.preflights = api.NoospherePreFlightListResponse{
		OK: true,
		Items: []api.NoospherePreFlightPack{
			{ID: "pf-empty-status", Title: "空状态待审单", Status: ""},
		},
	}
	pagePF.mu.Unlock()
	ttPF := ui.NewTester(func() { pagePF.View() }, 1280, 900)
	t.Cleanup(ttPF.Close)
	ttPF.Frame()
	if !ttPF.HasText("待判断 (1)") || !ttPF.HasText("空状态待审单") {
		t.Fatalf("empty-status PreFlight pack must appear under pending filter, texts=%v", ttPF.Texts())
	}

	// 3. HandleEvent refreshes active Self tab + overview on noosphere.* SSE events (NS-14)
	var selfHits, overviewHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/self") {
			selfHits.Add(1)
		}
		if strings.HasSuffix(r.URL.Path, "/overview") {
			overviewHits.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	stSSE := state.NewStore()
	stSSE.Navigate(state.RouteNoosphere, state.NoosphereTabFlow)
	pageSSE := NewPage(stSSE, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), PageCallbacks{})
	pageSSE.HandleEvent(api.EventEnvelope{Type: "noosphere.self.updated"})
	waitCond(t, 3*time.Second, func() bool {
		return selfHits.Load() >= 1 && overviewHits.Load() >= 1
	}, "SSE refresh for overview and active self tab")
}
