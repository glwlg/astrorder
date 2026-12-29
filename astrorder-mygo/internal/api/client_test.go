package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestClientRESTRoundtrips(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	record := func(method, path string) {
		mu.Lock()
		calls = append(calls, method+" "+path)
		mu.Unlock()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-secret" {
			http.Error(w, `{"detail":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		record(r.Method, r.URL.Path)

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/health":
			_ = json.NewEncoder(w).Encode(HealthInfo{Status: "ok", Service: "astrorder", Version: "0.1.29"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bootstrap":
			_ = json.NewEncoder(w).Encode(BootstrapPayload{
				ProtocolVersion: 2,
				Cursor:          42,
				Agents:          []Agent{{ID: "agy-1", Kind: "antigravity", Name: "Antigravity"}},
				Projects:        []Project{{ID: "proj-1", ProjectID: "astrorder", ProjectName: "Astrorder", Workspace: "/repo"}},
				Sessions:        []Session{{ID: "s-1", AgentID: "agy-1", Title: "Main", Workspace: "/repo", Status: "idle"}},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/preferences":
			var patch PreferencePatch
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			prefs := WorkspacePreferences{
				Appearance:  map[string]ProjectAppearance{},
				SessionPins: patch.SessionPins,
			}
			for k, v := range patch.Appearance {
				if v != nil {
					prefs.Appearance[k] = *v
				}
			}
			_ = json.NewEncoder(w).Encode(prefs)

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []Session{{ID: "s-1", AgentID: "agy-1", Title: "Main", Status: "idle"}},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			var req CreateSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(Session{ID: "s-new", AgentID: req.AgentID, Title: req.Title, Workspace: req.Workspace, Status: "idle"})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/sessions/s-1":
			var req UpdateSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			s := Session{ID: "s-1", AgentID: req.AgentID, Status: "idle"}
			if req.Title != nil {
				s.Title = *req.Title
			}
			if req.Workspace != nil {
				s.Workspace = *req.Workspace
			}
			_ = json.NewEncoder(w).Encode(s)

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s-1/archive":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "session": Session{ID: "s-1", AgentID: "agy-1", Archived: true}})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s-1/sync":
			_ = json.NewEncoder(w).Encode(Session{ID: "s-1", AgentID: "agy-1", Status: "running"})

		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/sessions/s-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": "s-1"})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/read-markers":
			var body struct {
				Markers map[string]SessionReadMarker `json:"markers"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{"markers": body.Markers})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/s-1/messages":
			if r.URL.Query().Get("before") != "cur-1" {
				http.Error(w, "missing before cursor", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":       []Message{{ID: "m-1", SessionID: "s-1", AgentID: "agy-1", Role: "assistant", Kind: "message", Text: "hello"}},
				"next_cursor": "cur-2",
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var body CommandPayload
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
			if body.ID == "" || body.AgentID == "" || body.SessionID == "" || body.Action == "" {
				http.Error(w, "missing required command fields", http.StatusUnprocessableEntity)
				return
			}
			_ = json.NewEncoder(w).Encode(Command{
				ID:        body.ID,
				AgentID:   body.AgentID,
				SessionID: body.SessionID,
				Action:    body.Action,
				State:     "accepted",
				Text:      body.Text,
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/s-1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []ModelChoice{
					{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (High)"},
					{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (XHigh)"},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s-1/model":
			_ = json.NewEncoder(w).Encode(SessionModelBinding{Provider: "antigravity", Model: "gemini-neon-xhigh"})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s-1/reasoning":
			_ = json.NewEncoder(w).Encode(map[string]any{"effort": "xhigh"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agy-accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []AgyAccount{{ID: "acc-1", Name: "Primary", Current: true}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/analytics/model-quota":
			used := 22.0
			_ = json.NewEncoder(w).Encode(ModelQuotaResponse{
				Model: r.URL.Query().Get("model"),
				Reports: []ModelQuotaReport{{
					Provider: "antigravity",
					Label:    "AGY",
					Quota: &struct {
						WeeklyPercent   *float64            `json:"weeklyPercent,omitempty"`
						FiveHourPercent *float64            `json:"fiveHourPercent,omitempty"`
						MonthlyPercent  *float64            `json:"monthlyPercent,omitempty"`
						CustomWindows   []QuotaCustomWindow `json:"customWindows,omitempty"`
					}{WeeklyPercent: &used},
				}},
			})

		case r.URL.Path == "/api/v1/draft-shelf":
			if r.URL.Query().Get("scope") == "" {
				http.Error(w, "missing scope", http.StatusUnprocessableEntity)
				return
			}
			if r.Method == http.MethodPut {
				var body DraftShelf
				dec := json.NewDecoder(r.Body)
				dec.DisallowUnknownFields()
				if err := dec.Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusUnprocessableEntity)
					return
				}
				body.Revision++
				_ = json.NewEncoder(w).Encode(body)
				return
			}
			_ = json.NewEncoder(w).Encode(DraftShelf{Revision: 3, Entries: []DraftShelfEntry{}})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/git/status":
			_ = json.NewEncoder(w).Encode(GitStatus{
				CurrentBranch: "main",
				Branches:      []string{"main", "feat/mygo"},
				ChangedFiles:  1,
				Files:         []GitFile{{Path: "go.mod", Status: "M"}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/git/diff-raw":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("diff --git a/go.mod b/go.mod\n+module astrorder.dev/mygo\n"))

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/git/branch":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/git/worktrees":
			_ = json.NewEncoder(w).Encode(GitWorktreesResponse{
				IsGitRepo: true,
				Workspace: "/repo",
				Worktrees: []GitWorktreeEntry{{Path: "/repo", Branch: "main", IsMain: true, IsCurrent: true}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/files/tree":
			_ = json.NewEncoder(w).Encode(FileTree{
				Root:  "/repo",
				Items: []FileTreeEntry{{Name: "go.mod", Path: "/repo/go.mod", IsDir: false, Size: 120}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/files/raw":
			_, _ = w.Write([]byte("module astrorder.dev/mygo\n"))

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/write-file":
			var body struct {
				Path         string  `json:"path"`
				Content      *string `json:"content"`
				SessionID    string  `json:"session_id"`
				ConnectionID string  `json:"connection_id"`
			}
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if body.Path == "" || body.Content == nil {
				http.Error(w, `{"detail":"Path and content are required"}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "path": body.Path})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/attachments":
			f, hdr, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(f)
			_ = f.Close()
			_ = json.NewEncoder(w).Encode(Attachment{
				ID:        "att-1",
				Name:      hdr.Filename,
				MediaType: "image/png",
				Size:      int64(len(data)),
				URL:       "/api/v1/attachments/att-1",
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/attachments/att-1":
			_, _ = w.Write([]byte("PNGDATA"))

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/blackboard":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"namespace": r.URL.Query().Get("namespace"),
				"count":     2,
				"items":     map[string]any{"b_key": "two", "a_key": "one"},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(ConciergeLiveState{
				BoundMode:         true,
				ActiveRealmID:     "work",
				StewardSessionKey: "agy-1::s-1",
				RealmSessionKeys:  map[string]string{"work": "agy-1::s-1"},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/noosphere/overview":
			_ = json.NewEncoder(w).Encode(NoosphereOverview{
				OK:            true,
				ActiveRealmID: "work",
				Realms:        []NoosphereRealm{{ID: "work", Slug: "work", Name: "工作", ManagedWorkspace: "/repo/noosphere-work"}},
				LiveSessions:  []NoosphereLiveSessionLink{{SessionID: "s-opscore", AgentID: "agy-1", RealmID: "work"}},
				Stats:         NoosphereOverviewStats{MemoryCount: 12, PrincipleCount: 4, PendingProposals: 2},
			})

		default:
			http.Error(w, "unhandled route: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "test-secret", srv.Client())
	ctx := context.Background()

	h, err := client.Health(ctx)
	if err != nil || h.Status != "ok" {
		t.Fatalf("Health failed: %+v, err=%v", h, err)
	}
	boot, err := client.Bootstrap(ctx)
	if err != nil || boot.Cursor != 42 || len(boot.Projects) != 1 || len(boot.Sessions) != 1 {
		t.Fatalf("Bootstrap failed: %+v, err=%v", boot, err)
	}
	prefs, err := client.UpdateProjectAppearance(ctx, "proj-1", &ProjectAppearance{Icon: "glass-orbit", Color: "blue"})
	if err != nil || prefs.Appearance["proj-1"].Icon != "glass-orbit" {
		t.Fatalf("UpdateProjectAppearance failed: %+v, err=%v", prefs, err)
	}
	if _, err := client.PinSession(ctx, "agy-1", "s-1", true); err != nil {
		t.Fatalf("PinSession failed: %v", err)
	}
	if _, err := client.RenameSession(ctx, "s-1", "agy-1", "Renamed"); err != nil {
		t.Fatalf("RenameSession failed: %v", err)
	}
	if archived, err := client.ArchiveSession(ctx, "s-1", "agy-1", true); err != nil || !archived.Archived {
		t.Fatalf("ArchiveSession failed: %+v, err=%v", archived, err)
	}
	if synced, err := client.SyncSession(ctx, "s-1", "agy-1"); err != nil || synced.Status != "running" {
		t.Fatalf("SyncSession failed: %+v, err=%v", synced, err)
	}
	if _, err := client.MarkSessionRead(ctx, ScopeKey("agy-1", "s-1"), SessionReadMarker{NoticeKey: "n1", Cursor: 42}); err != nil {
		t.Fatalf("MarkSessionRead failed: %v", err)
	}

	msgs, nextCur, err := client.ListMessages(ctx, "s-1", "agy-1", "cur-1", 50)
	if err != nil || len(msgs) != 1 || nextCur != "cur-2" {
		t.Fatalf("ListMessages failed: msgs=%v next=%q err=%v", msgs, nextCur, err)
	}
	cmd, err := client.SendMessage(ctx, SendMessageRequest{
		SessionID:     "s-1",
		AgentID:       "agy-1",
		Text:          "ship it",
		AttachmentIDs: []string{"att-1"},
		Provider:      "antigravity",
		Model:         "gemini-neon-xhigh",
		Effort:        "xhigh",
		WorktreePath:  "/repo-wt",
		Skills:        []string{"boost"},
	})
	if err != nil || cmd.Action != "send" || !strings.HasPrefix(cmd.Text, "/boost ") {
		t.Fatalf("SendMessage failed: %+v, err=%v", cmd, err)
	}
	if _, err := client.StopSession(ctx, "s-1", "agy-1"); err != nil {
		t.Fatalf("StopSession failed: %v", err)
	}
	if _, err := client.Approve(ctx, "s-1", "agy-1", "ap-1"); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if _, err := client.Reject(ctx, "s-1", "agy-1", "ap-1"); err != nil {
		t.Fatalf("Reject failed: %v", err)
	}

	models, err := client.ListSessionModels(ctx, "s-1", "agy-1")
	if err != nil || len(models) != 2 {
		t.Fatalf("ListSessionModels failed: %v, err=%v", models, err)
	}
	accs, err := client.ListAgyAccounts(ctx)
	if err != nil || len(accs) != 1 {
		t.Fatalf("ListAgyAccounts failed: %v, err=%v", accs, err)
	}
	mq, err := client.GetModelQuota(ctx, "antigravity/gemini-neon-high", "agy-1")
	if err != nil {
		t.Fatalf("GetModelQuota failed: %v", err)
	}
	sum := SummarizeQuota(&mq)
	if sum == nil || sum.Status != "healthy" || sum.Label != "余78%" {
		t.Fatalf("SummarizeQuota = %+v, want healthy 余78%%", sum)
	}

	shelf, err := client.GetDraftShelf(ctx, "project:proj-1")
	if err != nil || shelf.Revision != 3 {
		t.Fatalf("GetDraftShelf failed: %+v, err=%v", shelf, err)
	}
	saved, err := client.SaveDraftShelf(ctx, "project:proj-1", shelf.Revision, []DraftShelfEntry{{
		ID:      "d-1",
		SavedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Draft:   DraftState{Text: "hello", Attachments: []DraftAttachment{}},
	}})
	if err != nil || saved.Revision != 4 {
		t.Fatalf("SaveDraftShelf failed: %+v, err=%v", saved, err)
	}

	gs, err := client.GetGitStatus(ctx, "/repo", "s-1", "", false)
	if err != nil || gs.EffectiveBranch() != "main" {
		t.Fatalf("GetGitStatus failed: %+v, err=%v", gs, err)
	}
	diff, err := client.GetGitDiff(ctx, "/repo", "go.mod", "s-1", "", "")
	if err != nil || !strings.Contains(diff, "+module astrorder.dev/mygo") {
		t.Fatalf("GetGitDiff failed: %q, err=%v", diff, err)
	}
	if err := client.SwitchGitBranch(ctx, "/repo", "s-1", "", "feat/mygo", false); err != nil {
		t.Fatalf("SwitchGitBranch failed: %v", err)
	}
	wt, err := client.ListGitWorktrees(ctx, "/repo", "s-1", "")
	if err != nil || len(wt.Worktrees) != 1 {
		t.Fatalf("ListGitWorktrees failed: %+v, err=%v", wt, err)
	}
	ft, err := client.GetFileTree(ctx, "/repo", "", "s-1", "", 2)
	if err != nil || len(ft.Items) != 1 {
		t.Fatalf("GetFileTree failed: %+v, err=%v", ft, err)
	}
	content, err := client.ReadFile(ctx, "/repo/go.mod", "s-1", "")
	if err != nil || !strings.Contains(content, "astrorder.dev/mygo") {
		t.Fatalf("ReadFile failed: %q, err=%v", content, err)
	}
	if err := client.WriteFile(ctx, "/repo/go.mod", "module astrorder.dev/mygo\n", "s-1", "remote-artifact"); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	att, err := client.UploadAttachment(ctx, "shot.png", "image/png", []byte("PNGDATA"))
	if err != nil || att.ID != "att-1" {
		t.Fatalf("UploadAttachment failed: %+v, err=%v", att, err)
	}
	raw, err := client.FetchBytes(ctx, att.URL)
	if err != nil || string(raw) != "PNGDATA" {
		t.Fatalf("FetchBytes failed: %q, err=%v", string(raw), err)
	}
	bb, err := client.GetBlackboard(ctx, "global")
	if err != nil || len(bb.Entries) != 2 || bb.Entries[0].Key != "a_key" {
		t.Fatalf("GetBlackboard failed: %+v, err=%v", bb, err)
	}
	glance, err := client.GetNoosphereGlance(ctx, "work")
	if err != nil || glance.ActiveRealmName != "工作" || glance.MemoryCount != 12 || glance.PendingCount != 2 {
		t.Fatalf("GetNoosphereGlance failed: %+v, err=%v", glance, err)
	}
	nsSess, err := client.LookupNoosphereChatSession(ctx, boot.Sessions, "work")
	if err != nil || nsSess == nil || nsSess.ID != "s-1" {
		t.Fatalf("LookupNoosphereChatSession failed: %+v, err=%v", nsSess, err)
	}
	if err := client.DeleteSession(ctx, "s-1", "agy-1", DeleteSessionOptions{}); err != nil {
		t.Fatalf("DeleteSession failed: %v", err)
	}
}

func TestSubscribeEventsWebSocketReconnect(t *testing.T) {
	var connCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/ws-ticket" && r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "ticket-123", "expires_in": 60})
			return
		}
		if r.URL.Path != "/ws/v1/events" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("ticket") != "ticket-123" {
			http.Error(w, "missing ws ticket", http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		n := connCount.Add(1)
		ev := EventEnvelope{
			ID:        fmt.Sprintf("ev-%d", n),
			Cursor:    int64(100 + n),
			Type:      "message.delta",
			AgentID:   "agy-1",
			SessionID: "s-1",
			Data:      json.RawMessage(`{"id":"m1","text":"hi"}`),
		}
		raw, _ := json.Marshal(ev)
		_ = conn.Write(r.Context(), websocket.MessageText, raw)
		// Close first connection immediately to exercise auto-reconnect.
		if n == 1 {
			_ = conn.Close(websocket.StatusGoingAway, "bounce")
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan EventEnvelope, 4)
	go client.SubscribeEvents(ctx, func(ev EventEnvelope) {
		got <- ev
	}, WithBackoff(20*time.Millisecond, 50*time.Millisecond))

	for i := 1; i <= 2; i++ {
		select {
		case ev := <-got:
			if ev.Cursor != int64(100+i) {
				t.Fatalf("event %d cursor = %d, want %d", i, ev.Cursor, 100+i)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for event %d", i)
		}
	}
	cancel()
}

func TestSubscribeEventsSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, "event: message.delta\n")
		fmt.Fprint(w, `data: {"id":"e1","cursor":7,"agent_id":"a1","session_id":"s1","data":{"id":"m1","text":"chunk"}}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan EventEnvelope, 1)
	go client.SubscribeEvents(ctx, func(ev EventEnvelope) {
		got <- ev
		cancel()
	}, WithSSEPath("/api/v1/events/stream"))

	select {
	case ev := <-got:
		if ev.Type != "message.delta" || ev.Cursor != 7 {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE event")
	}
}

func TestDiscoverConfigReadsStateDir(t *testing.T) {
	dir := t.TempDir()
	prod := `{"ASTRORDER_BROWSER_SECRET":"from-prod-json","listen":"127.0.0.1:30999"}`
	if err := os.WriteFile(filepath.Join(dir, "production.json"), []byte(prod), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_API_URL", "")
	t.Setenv("ASTRORDER_BACKEND", "")
	t.Setenv("ASTRORDER_TOKEN", "")
	t.Setenv("ASTRORDER_BROWSER_SECRET", "")
	t.Setenv("ASTRORDER_STATE_DIR", dir)

	cfg := DiscoverConfig()
	if cfg.BaseURL != "http://127.0.0.1:30999" || cfg.Token != "from-prod-json" {
		t.Fatalf("DiscoverConfig() = %+v", cfg)
	}
}

func TestWriteFilePayloadAndErrors(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/system/write-file" {
			http.NotFound(w, r)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var strict struct {
			Path         string  `json:"path"`
			Content      *string `json:"content"`
			SessionID    string  `json:"session_id"`
			ConnectionID string  `json:"connection_id"`
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&strict); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if strict.Content == nil {
			http.Error(w, `{"detail":"content required"}`, http.StatusBadRequest)
			return
		}
		gotBody = nil
		_ = json.Unmarshal(raw, &gotBody)
		if strings.HasSuffix(strict.Path, ".exe") {
			http.Error(w, `{"detail":"Extension .exe is not allowed for write"}`, http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "path": strict.Path})
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx := context.Background()

	// Empty content must still be sent as "content":"" so server pointer validation passes.
	if err := client.WriteFile(ctx, "/repo/notes.md", "", "s-1", ""); err != nil {
		t.Fatalf("WriteFile empty content failed: %v", err)
	}
	if v, ok := gotBody["content"]; !ok || v != "" {
		t.Fatalf("expected content=\"\" in JSON payload, got %#v", gotBody)
	}
	if _, hasConn := gotBody["connection_id"]; hasConn {
		t.Fatalf("expected connection_id omitted when empty, got %#v", gotBody)
	}

	// Remote connection_id + non-empty content.
	if err := client.WriteFile(ctx, "/repo/main.go", "package main\n", "s-1", "ssh-123"); err != nil {
		t.Fatalf("WriteFile with connection_id failed: %v", err)
	}
	if gotBody["path"] != "/repo/main.go" || gotBody["content"] != "package main\n" || gotBody["session_id"] != "s-1" || gotBody["connection_id"] != "ssh-123" {
		t.Fatalf("unexpected payload: %#v", gotBody)
	}

	// Server error propagates as *APIError.
	err := client.WriteFile(ctx, "/repo/bad.exe", "nope", "s-1", "")
	if err == nil {
		t.Fatal("expected error for forbidden extension")
	}
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 *APIError, got %T %v", err, err)
	}
}
