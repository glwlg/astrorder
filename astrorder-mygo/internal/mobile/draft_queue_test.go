package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestResolveProjectDraftShelfMatchesCanonicalWebScope(t *testing.T) {
	sessLinux := api.Session{
		ID:           "s-1",
		AgentID:      "agy-1",
		ConnectionID: "wsl",
		Workspace:    "/home/luwei/workspace/glwlg/astrorder/",
		ProjectID:    "proj-astrorder",
		ProjectName:  "astrorder",
	}
	scope, label, ok := state.ResolveProjectDraftShelf(sessLinux, api.Project{}, api.Agent{})
	if !ok || scope != "project-shelf:connection:wsl::ws:/home/luwei/workspace/glwlg/astrorder" || label != "astrorder" {
		t.Fatalf("unexpected linux scope: scope=%q label=%q ok=%v", scope, label, ok)
	}

	sessWin := api.Session{
		ID:        "s-2",
		AgentID:   "codex-local",
		Workspace: `C:\Users\Luwei\Work\Demo\`,
	}
	scopeWin, labelWin, okWin := state.ResolveProjectDraftShelf(sessWin, api.Project{}, api.Agent{})
	if !okWin || scopeWin != "project-shelf:connection:local::ws:c:/users/luwei/work/demo" || labelWin != "Demo" {
		t.Fatalf("unexpected windows scope: scope=%q label=%q ok=%v", scopeWin, labelWin, okWin)
	}

	// Real-time draft_shelf.updated SSE event must hydrate Store.Drafts directly.
	st := state.NewStore()
	evData, _ := json.Marshal(map[string]any{
		"scope":    scope,
		"revision": 4,
		"entries": []api.DraftShelfEntry{
			{
				ID:                 "pc-draft-1",
				SavedAt:            time.Now().UTC().Format(time.RFC3339Nano),
				SourceSessionTitle: "PC 会话",
				Draft:              api.DraftState{Text: "来自 PC 端的实时草稿", Attachments: []api.DraftAttachment{}},
			},
		},
	})
	if !st.ApplyEvent(api.EventEnvelope{Type: "draft_shelf.updated", Data: evData}) {
		t.Fatal("expected draft_shelf.updated event to be applied")
	}
	st.Read(func(s *state.State) {
		list := s.Drafts.List(scope)
		if len(list) != 1 || list[0].Text != "来自 PC 端的实时草稿" || s.Drafts.Revision(scope) != 4 {
			t.Fatalf("unexpected hydrated drafts: rev=%d list=%+v", s.Drafts.Revision(scope), list)
		}
	})
}

func TestMobileDraftShelfSyncsWithServerAndShowsBottomSheet(t *testing.T) {
	var mu sync.Mutex
	savedScopes := []string{}
	savedEntries := []api.DraftShelfEntry{}
	var rev int64 = 1
	serverEntries := []api.DraftShelfEntry{
		{
			ID:                 "pc-1",
			SavedAt:            time.Now().UTC().Format(time.RFC3339Nano),
			SourceSessionTitle: "PC 架构讨论",
			Draft:              api.DraftState{Text: "PC 端暂存的草稿内容", Attachments: []api.DraftAttachment{}},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/draft-shelf" {
			scope := r.URL.Query().Get("scope")
			mu.Lock()
			defer mu.Unlock()
			switch r.Method {
			case http.MethodGet:
				_ = json.NewEncoder(w).Encode(api.DraftShelf{Revision: rev, Entries: serverEntries})
			case http.MethodPut:
				var body api.DraftShelf
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				rev++
				serverEntries = body.Entries
				savedScopes = append(savedScopes, scope)
				savedEntries = append([]api.DraftShelfEntry(nil), body.Entries...)
				_ = json.NewEncoder(w).Encode(api.DraftShelf{Revision: rev, Entries: serverEntries})
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	st := state.NewStore()
	sess := api.Session{
		ID:           "sess-1",
		AgentID:      "agy-1",
		Title:        "移动端会话",
		Workspace:    "/home/luwei/workspace/demo",
		ConnectionID: "wsl",
		ProjectID:    "proj-demo",
		ProjectName:  "demo",
		Status:       "idle",
	}
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "Antigravity", ConnectionID: "wsl"}},
		Projects: []api.Project{{ID: "proj-demo", ProjectID: "proj-demo", ProjectName: "demo", Workspace: sess.Workspace}},
		Sessions: []api.Session{sess},
	})
	st.SetActiveSession(sess.AgentID, sess.ID)

	cl := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok"})

	expectedScope := "project-shelf:connection:wsl::ws:/home/luwei/workspace/demo"
	app.fetchMobileDraftShelfAsync(sess, api.Project{}, api.Agent{ConnectionID: "wsl"}, expectedScope)

	// Render mobile chat and click 草稿箱 with empty composer -> opens bottom sheet showing PC draft!
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		app.View(c)
	}, 390, 844)
	tt.Frame()

	if err := tt.Click("草稿箱"); err != nil {
		t.Fatalf("click 草稿箱 failed: %v", err)
	}
	tt.Frame()
	if app.activeSessionSheet != "draft-shelf" {
		t.Fatalf("expected draft-shelf sheet open, got %q", app.activeSessionSheet)
	}
	if !tt.HasText("PC 端暂存的草稿内容") {
		t.Fatalf("expected PC draft visible in mobile sheet, texts=%v", tt.Texts())
	}

	// Click 恢复 -> puts PC draft into composerInput and syncs removal to server!
	if err := tt.Click("恢复草稿"); err != nil {
		t.Fatalf("click 恢复草稿 failed: %v", err)
	}
	tt.Frame()
	if app.composerInput != "PC 端暂存的草稿内容" {
		t.Fatalf("composerInput=%q, want PC draft text", app.composerInput)
	}

	// Wait briefly for async PUT /api/v1/draft-shelf
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := len(savedScopes) > 0
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(savedScopes) == 0 || savedScopes[0] != expectedScope || len(savedEntries) != 0 {
		t.Fatalf("expected PUT to canonical scope %q with 0 remaining entries, got scopes=%v entries=%+v", expectedScope, savedScopes, savedEntries)
	}
	mu.Unlock()

	// Now stash new mobile text -> syncs back to server under the exact same canonical scope!
	app.composerInput = "手机端新暂存的草稿"
	tt.Frame()
	if err := tt.Click("草稿箱"); err != nil {
		t.Fatalf("stash click 草稿箱 failed: %v", err)
	}
	tt.Frame()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := len(savedScopes) >= 2
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(savedScopes) < 2 || savedScopes[1] != expectedScope || len(savedEntries) != 1 || savedEntries[0].Draft.Text != "手机端新暂存的草稿" {
		t.Fatalf("expected mobile stash synced to %q, got scopes=%v entries=%+v", expectedScope, savedScopes, savedEntries)
	}
	mu.Unlock()
}

func TestMobileRunningSessionEnqueuesAndDisplaysSyncedQueueStrip(t *testing.T) {
	var mu sync.Mutex
	var submitted []api.CommandPayload
	var cancelledIDs []string
	var sentNowIDs []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/commands" && r.Method == http.MethodPost:
			var body api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			submitted = append(submitted, body)
			mu.Unlock()
			stateStr := "accepted"
			if body.Action == "enqueue" {
				stateStr = "queued"
			}
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        "srv-cmd-1",
				SessionID: body.SessionID,
				AgentID:   body.AgentID,
				Action:    body.Action,
				State:     stateStr,
				Text:      body.Text,
			})
		case strings.HasPrefix(r.URL.Path, "/api/v1/commands/") && r.Method == http.MethodDelete:
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) >= 4 {
				mu.Lock()
				cancelledIDs = append(cancelledIDs, parts[3])
				mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(api.Command{ID: "srv-cmd-1", State: "cancelled"})
		case strings.HasSuffix(r.URL.Path, "/send") && r.Method == http.MethodPost:
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) >= 4 {
				mu.Lock()
				sentNowIDs = append(sentNowIDs, parts[3])
				mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(api.Command{ID: "pc-q-1", SessionID: "sess-run", AgentID: "agy-1", Action: "send", State: "accepted"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	sess := api.Session{
		ID:      "sess-run",
		AgentID: "agy-1",
		Title:   "运行中会话",
		Status:  "running",
	}
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "Antigravity"}},
		Sessions: []api.Session{sess},
	})
	st.SetActiveSession(sess.AgentID, sess.ID)

	cl := api.NewClient(api.Config{BaseURL: srv.URL, Token: "tok"})
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok"})
	app.composerInput = "手机端排队的下一条指令"

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		app.View(c)
	}, 390, 844)
	tt.Frame()

	// 1. Sending while running MUST enqueue (action:"enqueue") and NOT push a fake user message!
	if err := tt.Click("加入待发送队列"); err != nil {
		t.Fatalf("click 加入待发送队列 failed: %v", err)
	}
	tt.Frame()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := len(submitted) > 0
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(submitted) != 1 || submitted[0].Action != "enqueue" || submitted[0].Text != "手机端排队的下一条指令" {
		t.Fatalf("expected action=enqueue submitted, got %+v", submitted)
	}
	mu.Unlock()

	st.Read(func(s *state.State) {
		if len(s.Messages[sess.Key()]) != 0 {
			t.Fatalf("enqueueing while running must NOT append optimistic user bubble, got %d messages", len(s.Messages[sess.Key()]))
		}
	})

	tt.Frame()
	if !tt.HasText("待发送队列 · 1 条") || !tt.HasText("手机端排队的下一条指令") {
		t.Fatalf("expected queued strip above composer, texts=%v", tt.Texts())
	}

	// 2. Simulate PC queueing a command arriving over SSE command.upsert -> Mobile sees it immediately!
	pcCmdBytes, _ := json.Marshal(api.Command{
		ID:        "pc-q-1",
		SessionID: "sess-run",
		AgentID:   "agy-1",
		Action:    "enqueue",
		State:     "queued",
		Text:      "PC 端排队的补充需求",
	})
	st.ApplyEvent(api.EventEnvelope{Type: "command.upsert", AgentID: "agy-1", SessionID: "sess-run", Data: pcCmdBytes})
	tt.Frame()
	if !tt.HasText("待发送队列 · 2 条") || !tt.HasText("PC 端排队的补充需求") {
		t.Fatalf("expected PC queued command synced live to mobile strip, texts=%v", tt.Texts())
	}

	// 3. Edit first queued item -> cancels on server and restores text into mobile composer!
	if err := tt.Click("编辑排队消息"); err != nil {
		t.Fatalf("click 编辑排队消息 failed: %v", err)
	}
	tt.Frame()
	if app.composerInput == "" {
		t.Fatalf("expected edited queued command text restored into composer")
	}

	// 4. Steer remaining queued item via 立即引导 -> calls /send-now!
	if err := tt.Click("立即引导"); err != nil {
		t.Fatalf("click 立即引导 failed: %v", err)
	}
	tt.Frame()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := len(sentNowIDs) > 0 && len(cancelledIDs) > 0
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(cancelledIDs) == 0 || len(sentNowIDs) == 0 {
		t.Fatalf("expected both cancel and send-now API calls, cancelled=%v sentNow=%v", cancelledIDs, sentNowIDs)
	}
	mu.Unlock()
}
