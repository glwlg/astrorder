//go:build !js

package sidecar

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui/editor"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestWave3TerminalSSHWSFramingAndSessionIsolation(t *testing.T) {
	// 1. Remote SSH connection IDs (including UUIDs) must NEVER be misclassified as WSL on Windows.
	sshOpts := buildWorkspaceTerminalOptionsForOS("windows", "/srv/prod/app", "8f4c1a2e-9b3d-4c5e-a123-456789abcdef", resolveLocalWorkspaceDir)
	if len(sshOpts.Command) != 0 {
		t.Fatalf("remote SSH must not spawn local wsl.exe command, got %v", sshOpts.Command)
	}
	if sshOpts.MinimumContrast < 4.5 {
		t.Fatalf("expected MinimumContrast >= 4.5, got %v", sshOpts.MinimumContrast)
	}

	// 2. Windows cd command uses /d and strips embedded quotes instead of POSIX escaping.
	if got := shellCdCommand(`D:\My Projects\demo`); got != `cd /d "D:\My Projects\demo"` {
		t.Fatalf("shellCdCommand(win) = %q, want %q", got, `cd /d "D:\My Projects\demo"`)
	}

	// 3. Framed WebSocket terminal conn sends raw stdin as Binary (immune to '{' JSON control injection),
	//    sends Resize as Text JSON control frame, tracks cursor seq, and sends close frame on Close().
	var (
		mu             sync.Mutex
		gotBinaryIn    []string
		gotControlIn   []string
		gotQuery       string
		gotOrigin      string
		gotAuth        string
		serverDoneChan = make(chan struct{})
	)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotQuery = r.URL.RawQuery
		gotOrigin = r.Header.Get("Origin")
		gotAuth = r.Header.Get("Authorization")
		mu.Unlock()
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		defer close(serverDoneChan)

		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"opened","stream_id":"s1","replay_through_chunk_seq":3}`))
		_ = c.Write(r.Context(), websocket.MessageBinary, []byte("hello-ssh-pty"))
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"cursor","seq":7}`))

		for {
			kind, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			mu.Lock()
			if kind == websocket.MessageBinary {
				gotBinaryIn = append(gotBinaryIn, string(data))
			} else {
				gotControlIn = append(gotControlIn, string(data))
			}
			mu.Unlock()
			if kind == websocket.MessageText && strings.Contains(string(data), `"close"`) {
				return
			}
		}
	}))
	defer wsSrv.Close()

	connIface, err := dialWSTerminalConn(context.Background(), wsTerminalDialConfig{
		BaseURL:      wsSrv.URL,
		Token:        "secret-tok",
		SessionID:    "sess-ssh-1",
		AgentID:      "codex",
		ConnectionID: "prod-uuid-1",
		TerminalID:   "term-1",
	})
	if err != nil {
		t.Fatalf("dialWSTerminalConn: %v", err)
	}
	wsConn := connIface.(*wsTerminalConn)

	buf := make([]byte, 64)
	n, err := wsConn.Read(buf)
	if err != nil || string(buf[:n]) != "hello-ssh-pty" {
		t.Fatalf("Read() = (%q, %v), want hello-ssh-pty", string(buf[:n]), err)
	}

	// Send JSON-looking payload as stdin -> MUST go as Binary frame (never parsed as close control!).
	injected := `{"type":"close"}`
	if _, err := wsConn.Write([]byte(injected)); err != nil {
		t.Fatalf("Write(injected): %v", err)
	}
	if err := wsConn.Resize(120, 42); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	time.Sleep(110 * time.Millisecond) // allow debounced resize flush
	if err := wsConn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case <-serverDoneChan:
	case <-time.After(2 * time.Second):
		t.Fatal("WS server did not receive close frame")
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(gotQuery, "protocol=framed") || !strings.Contains(gotQuery, "terminal_id=term-1") || !strings.Contains(gotQuery, "session_id=sess-ssh-1") {
		t.Fatalf("unexpected WS query: %q", gotQuery)
	}
	if gotAuth != "Bearer secret-tok" || gotOrigin == "" {
		t.Fatalf("unexpected auth=%q origin=%q", gotAuth, gotOrigin)
	}
	if len(gotBinaryIn) != 1 || gotBinaryIn[0] != injected {
		t.Fatalf("expected injected JSON delivered verbatim as Binary frame, got %v", gotBinaryIn)
	}
	foundResize, foundClose := false, false
	for _, ctrl := range gotControlIn {
		if strings.Contains(ctrl, `"type":"resize"`) && strings.Contains(ctrl, `"cols":120`) {
			foundResize = true
		}
		if strings.Contains(ctrl, `"type":"close"`) {
			foundClose = true
		}
	}
	if !foundResize || !foundClose {
		t.Fatalf("expected resize and close control frames, got %v", gotControlIn)
	}
}

type fakeTermConn struct {
	closed atomic.Bool
}

func (f *fakeTermConn) Read(_ []byte) (int, error)  { return 0, io.EOF }
func (f *fakeTermConn) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeTermConn) Close() error {
	f.closed.Store(true)
	return nil
}

func TestWave3TerminalCloseTabReleasesPTYAndSessionSwitchIsolatesScope(t *testing.T) {
	store := newSeededStore()
	store.Update(func(st *state.State) {
		st.Sessions[api.ScopeKey("codex", "s-ssh")] = api.Session{
			ID:           "s-ssh",
			AgentID:      "codex",
			Title:        "Remote Prod",
			Workspace:    "/srv/prod",
			ConnectionID: "prod-uuid-9",
			Status:       "idle",
		}
	})
	client := api.NewClientWithHTTP("http://127.0.0.1:9999", "tok", http.DefaultClient)
	panel := New(store, client)
	defer panel.Release()

	var (
		mu          sync.Mutex
		dialed      []wsTerminalDialConfig
		started     []terminal.Options
		closedTerms atomic.Int32
		fakeConn    = &fakeTermConn{}
	)
	panel.mu.Lock()
	panel.termState.appReadyFn = func() bool { return true }
	panel.termState.hasGhosttyFn = func() (string, bool) { return "/fake/libghostty-vt.so", true }
	panel.termState.dialWSConnFn = func(_ context.Context, cfg wsTerminalDialConfig) (io.ReadWriteCloser, error) {
		mu.Lock()
		dialed = append(dialed, cfg)
		mu.Unlock()
		return fakeConn, nil
	}
	panel.termState.newTerminalFn = func(opts terminal.Options) (*terminal.Terminal, error) {
		mu.Lock()
		started = append(started, opts)
		mu.Unlock()
		return &terminal.Terminal{}, nil
	}
	panel.termState.closeTerminalFn = func(_ *terminal.Terminal) error {
		closedTerms.Add(1)
		return nil
	}
	panel.mu.Unlock()

	tt := makePanelTester(t, store, panel, 960, 720)
	panel.OpenTab(state.SidecarTerminal)
	waitUntil(t, tt, store, "local terminal started", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(started) == 1
	})

	// Switch to remote SSH session and open its Terminal -> must dial WS terminal with Conn != nil,
	// OpenLink != nil, MinimumContrast >= 4.5 (never reusing Session 1's local PTY!).
	store.SetActiveSession("codex", "s-ssh")
	panel.OpenTab(state.SidecarTerminal)
	waitUntil(t, tt, store, "SSH terminal started", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(dialed) == 1 && len(started) >= 2
	})

	mu.Lock()
	lastOpts := started[len(started)-1]
	mu.Unlock()
	if lastOpts.Conn == nil || lastOpts.OpenLink == nil || lastOpts.OnZoom == nil || lastOpts.MinimumContrast < 4.5 {
		t.Fatalf("expected SSH terminal opts with Conn, OpenLink, OnZoom, MinimumContrast>=4.5; got %+v", lastOpts)
	}

	// Switch back to Session 1 -> must re-select Session 1's isolated local PTY without spawning a 3rd PTY.
	store.SetActiveSession("agy-1", "sess-1")
	tt.Frame()
	panel.mu.Lock()
	activeAfterSwitchBackWS := panel.termState.workspace
	activeAfterSwitchBackConn := panel.termState.connectionID
	panel.mu.Unlock()
	if activeAfterSwitchBackWS != "/ws/demo" || activeAfterSwitchBackConn != "" {
		t.Fatalf("switching back to Session 1 should isolate back to local /ws/demo PTY, got ws=%q conn=%q", activeAfterSwitchBackWS, activeAfterSwitchBackConn)
	}
	mu.Lock()
	startedCount := len(started)
	mu.Unlock()
	if startedCount != 2 {
		t.Fatalf("expected exactly 2 isolated terminals (1 local + 1 SSH), got %d", startedCount)
	}

	// Closing SidecarTerminal tab must immediately release all PTYs and WS connections.
	panel.CloseTab(state.SidecarTerminal)
	if !fakeConn.closed.Load() {
		t.Fatal("expected CloseTab(SidecarTerminal) to immediately close active terminal Conn/PTY")
	}
	if closedTerms.Load() < 2 {
		t.Fatalf("expected CloseTab(SidecarTerminal) to close both local and SSH terminal instances, got %d", closedTerms.Load())
	}
}

func TestWave3OpenPathDeadCodeRemovedAndCanonicalFileKey(t *testing.T) {
	var openedAPI atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/open-file":
			openedAPI.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "opened": "/ws/demo/src/main.go"})
		case "/api/v1/files/raw":
			_, _ = w.Write([]byte("package main\n"))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	// P0-4: New() must NOT pre-install openPathFn (which previously made WSL/SSH/API paths dead code).
	if panel.openPathFn != nil {
		t.Fatal("expected panel.openPathFn == nil by default in production New()")
	}
	panel.openFileViaSystemAPI(panel.snapshot(), "/ws/demo/src/main.go", "open")
	deadline := time.Now().Add(2 * time.Second)
	for !openedAPI.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !openedAPI.Load() {
		t.Fatal("expected openFileViaSystemAPI to call POST /api/v1/system/open-file when openPathFn is nil")
	}

	// P1-13: Relative path from Chat and full path from FileTree must unify onto one canonical tab key.
	panel.OpenFile("src/main.go")
	panel.OpenFile("/ws/demo/src/main.go")
	var openTabs []state.SidecarTab
	var selPath string
	store.Read(func(st *state.State) {
		openTabs = append([]state.SidecarTab(nil), st.Sidecar.OpenTabs...)
		selPath = st.Sidecar.SelectedFilePath
	})
	if selPath != "/ws/demo/src/main.go" {
		t.Fatalf("expected canonical SelectedFilePath /ws/demo/src/main.go, got %q", selPath)
	}
	fileTabs := 0
	for _, tab := range openTabs {
		if _, ok := SidecarFilePath(tab); ok {
			fileTabs++
		}
	}
	if fileTabs != 1 {
		t.Fatalf("expected 1 deduplicated file tab, got %d (%v)", fileTabs, openTabs)
	}
}

func TestWave3UTF8SafeFindReplaceAndUnboundedReplaceAll(t *testing.T) {
	// Turkish dotted capital 'İ' (2 bytes -> "i\u0307" 3 bytes in strings.ToLower) + Kelvin 'K' (3 bytes -> "k" 1 byte).
	src := "Prefix İstanb\u0075l Kelvin Target and TARGET end"
	matches := computeTextMatches(src, "target", false)
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches, got %d (%+v)", len(matches), matches)
	}
	if src[matches[0].Start:matches[0].End] != "Target" || src[matches[1].Start:matches[1].End] != "TARGET" {
		t.Fatalf("UTF-8 offset drift! slices=(%q, %q)", src[matches[0].Start:matches[0].End], src[matches[1].Start:matches[1].End])
	}

	// Verify replaceAll handles >2000 matches cleanly and preserves valid UTF-8.
	var sb strings.Builder
	sb.WriteString("İK ")
	for i := 0; i < 2105; i++ {
		sb.WriteString("foo ")
	}
	buf := editor.NewBuffer(sb.String())
	doc := newOpenFileDoc("/ws/demo/big.txt", "source")
	doc.editorState = &editor.State{Buffer: buf}
	doc.findOpen.Set(true)
	doc.findQuery.Set("FOO")
	doc.findReplaceText.Set("bar")

	store := newSeededStore()
	panel := New(store, nil)
	replaced := panel.replaceAllFindMatches(theme.For(false), doc)
	if replaced != 2105 {
		t.Fatalf("replaceAllFindMatches replaced %d, want 2105", replaced)
	}
	got := bufferContent(buf)
	if !utf8.ValidString(got) || strings.Contains(got, "foo") || strings.Count(got, "bar") != 2105 {
		t.Fatalf("unexpected replaced content: validUTF8=%v barCount=%d", utf8.ValidString(got), strings.Count(got, "bar"))
	}
}

func TestWave3InlinePreviewAndLocalFileURI(t *testing.T) {
	if got := localFileURI(`C:\Users\dev\preview.html`); got != "file:///C:/Users/dev/preview.html" {
		t.Fatalf("localFileURI(win) = %q, want file:///C:/Users/dev/preview.html", got)
	}
	if isKnownBinaryFile("/ws/demo/mesh.obj") {
		t.Fatal(".obj 3D file must not be classified as unpreviewable binary")
	}
	for _, tc := range []struct {
		kind string
		code string
	}{
		{"mermaid", "graph TD; A-->B;"},
		{"drawio", "<mxfile><diagram id='1'/></mxfile>"},
		{"excalidraw", `{"type":"excalidraw","elements":[]}`},
		{"three", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"},
	} {
		spec, ok := buildInlinePreviewSpecWithBackend(tc.kind, "demo", tc.code, true)
		if !ok {
			t.Fatalf("buildInlinePreviewSpecWithBackend(%s) returned !ok", tc.kind)
		}
		if !strings.HasPrefix(spec.TargetURL, "/sidecar-preview?") || !strings.Contains(spec.TargetURL, "kind="+tc.kind) {
			t.Fatalf("%s inline preview TargetURL = %q, want /sidecar-preview?...kind=%s", tc.kind, spec.TargetURL, tc.kind)
		}
		if spec.LocalPath == "" {
			t.Fatalf("%s inline preview expected materialized LocalPath", tc.kind)
		}
	}
}

func TestWave3ConcurrentMultiFileSaveAndConflict409Modal(t *testing.T) {
	var (
		mu             sync.Mutex
		writeCalls     []map[string]any
		conflictOnce   = true
		savedContents  = map[string]string{}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/raw":
			w.Header().Set("X-Astrorder-File-Mtime-Ms", "1700000000000")
			_, _ = w.Write([]byte("initial\n"))
		case "/api/v1/system/write-file":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			writeCalls = append(writeCalls, body)
			pathStr, _ := body["path"].(string)
			contentStr, _ := body["content"].(string)
			_, hasExpectedSHA := body["expected_sha256"]
			if strings.HasSuffix(pathStr, "conflict.go") && hasExpectedSHA && conflictOnce {
				conflictOnce = false
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"detail":           "文件已被外部修改，请刷新或确认覆盖",
					"code":             "file_conflict",
					"current_mtime_ms": 1700000099999,
				})
				return
			}
			savedContents[pathStr] = contentStr
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":   "ok",
				"path":     pathStr,
				"mtime_ms": 1700000100000,
			})
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	tt := makePanelTester(t, store, panel, 960, 720)

	// Open conflict.go, edit it, and trigger save -> server returns 409 -> modal opens.
	panel.OpenFile("/ws/demo/conflict.go")
	waitUntil(t, tt, store, "conflict.go loaded", func() bool {
		return panel.CodeContent() == "initial\n"
	})
	panel.SetEditorContent("local edit\n")
	if !panel.IsCodeDirty() {
		t.Fatal("expected O(1) IsCodeDirty() == true after edit")
	}
	panel.saveFileContent(panel.snapshot(), "/ws/demo/conflict.go", "local edit\n")
	waitUntil(t, tt, store, "save conflict modal open", func() bool {
		return panel.fileModalOpenSig().Peek() && panel.fileModalKind == "save-conflict"
	})

	// Click "强制覆盖保存" -> retries without expected_sha256 and succeeds!
	if err := tt.Click("使用当前编辑器内容覆盖磁盘文件"); err != nil {
		t.Fatalf("click overwrite: %v", err)
	}
	waitUntil(t, tt, store, "overwrite succeeded", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return savedContents["/ws/demo/conflict.go"] == "local edit\n"
	})
	waitUntil(t, tt, store, "dirty cleared after overwrite", func() bool {
		return !panel.IsCodeDirty()
	})
}

func TestWave3ChangesStageUnstageDiscardAndWorktreePanel(t *testing.T) {
	var (
		mu             sync.Mutex
		stageCalled    bool
		unstageCalled  bool
		discardCalled  bool
		createdBranch  string
		removedWTPath  string
		prunedWT       bool
		switchedBranch string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/git/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":         "ok",
				"workspace":      "/ws/demo",
				"current_branch": "main",
				"branches":       []string{"main", "feat/ui"},
				"changed_files":  1,
				"staged_count":   1,
				"unstaged_count": 1,
				"insertions":     5,
				"deletions":      2,
				"files": []map[string]any{
					{
						"path":       "src/new_name.go",
						"old_path":   "src/old_name.go",
						"status":     "renamed",
						"staged":     true,
						"unstaged":   true,
						"insertions": 5,
						"deletions":  2,
					},
				},
			})
		case "/api/v1/git/diff-raw":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("diff --git a/src/new_name.go b/src/new_name.go\n--- a/src/new_name.go\n+++ b/src/new_name.go\n@@ -1,1 +1,2 @@\n package main\n+// edited\n"))
		case "/api/v1/git/stage":
			mu.Lock()
			stageCalled = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/git/unstage":
			mu.Lock()
			unstageCalled = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/git/discard":
			mu.Lock()
			discardCalled = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/git/branch":
			var body struct {
				Branch string `json:"branch"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			switchedBranch = body.Branch
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"ok","current_branch":"` + body.Branch + `"}`))
		case "/api/v1/git/worktrees":
			if r.Method == http.MethodPost {
				var body api.CreateWorktreeRequest
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				createdBranch = body.Branch
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(api.GitWorktreeAddResult{
					Path:   "/ws/demo-wt-" + body.Branch,
					Branch: body.Branch,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(api.GitWorktreesResponse{
				IsGitRepo:     true,
				CurrentBranch: "main",
				Worktrees: []api.GitWorktreeEntry{
					{Path: "/ws/demo", Branch: "main", IsMain: true, IsCurrent: true},
					{Path: "/ws/demo-feat", Branch: "feat/parallel", Dirty: true, ChangedFiles: 2},
				},
			})
		case "/api/v1/git/worktrees/remove":
			var body struct {
				TargetPath string `json:"target_path"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			removedWTPath = body.TargetPath
			mu.Unlock()
			_, _ = w.Write([]byte(`{"removed_path":"` + body.TargetPath + `"}`))
		case "/api/v1/git/worktrees/prune":
			mu.Lock()
			prunedWT = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"pruned":true}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	tt := makePanelTester(t, store, panel, 980, 740)
	panel.OpenTab(state.SidecarChanges)
	waitUntil(t, tt, store, "changes loaded", func() bool {
		return tt.HasText("new_name.go") && tt.HasText("部分暂存")
	})

	// Stage, Unstage, Discard (with confirmation modal)
	if err := tt.Click("暂存·new_name.go"); err != nil {
		t.Fatalf("click stage: %v", err)
	}
	waitUntil(t, tt, store, "stage called", func() bool {
		mu.Lock()
		ok := stageCalled
		mu.Unlock()
		panel.mu.Lock()
		busy := panel.gitMutating
		panel.mu.Unlock()
		return ok && !busy
	})
	tt.Frame()

	if err := tt.Click("取消暂存·new_name.go"); err != nil {
		t.Fatalf("click unstage: %v", err)
	}
	waitUntil(t, tt, store, "unstage called", func() bool {
		mu.Lock()
		ok := unstageCalled
		mu.Unlock()
		panel.mu.Lock()
		busy := panel.gitMutating
		panel.mu.Unlock()
		return ok && !busy
	})
	tt.Frame()

	if err := tt.Click("丢弃·new_name.go"); err != nil {
		t.Fatalf("click discard: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认丢弃变更"); err != nil {
		t.Fatalf("confirm discard: %v", err)
	}
	waitUntil(t, tt, store, "discard called", func() bool { mu.Lock(); defer mu.Unlock(); return discardCalled })

	// Branch switcher
	panel.switchGitBranch(panel.snapshot(), "feat/ui")
	waitUntil(t, tt, store, "branch switched", func() bool { mu.Lock(); defer mu.Unlock(); return switchedBranch == "feat/ui" })

	// Switch to Worktree sub-tab and exercise List / Create / Prune / Remove.
	if err := tt.Click("Worktree"); err != nil {
		t.Fatalf("click Worktree sub-tab: %v", err)
	}
	waitUntil(t, tt, store, "worktrees loaded", func() bool {
		return tt.HasText("feat/parallel") && tt.HasText("新建 Worktree")
	})

	if err := tt.Click("新建 Worktree"); err != nil {
		t.Fatalf("click 新建 Worktree: %v", err)
	}
	tt.Frame()
	panel.fileModalInputSig().Set("feat/new-wt")
	tt.Frame()
	if err := tt.Click("确认创建 Worktree"); err != nil {
		t.Fatalf("confirm create worktree: %v", err)
	}
	waitUntil(t, tt, store, "worktree created", func() bool { mu.Lock(); defer mu.Unlock(); return createdBranch == "feat/new-wt" })

	if err := tt.Click("清理 Prune"); err != nil {
		t.Fatalf("click Prune: %v", err)
	}
	waitUntil(t, tt, store, "worktrees pruned", func() bool { mu.Lock(); defer mu.Unlock(); return prunedWT })

	if err := tt.Click("移除"); err != nil {
		t.Fatalf("click 移除 worktree: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认移除 Worktree"); err != nil {
		t.Fatalf("confirm remove worktree: %v", err)
	}
	waitUntil(t, tt, store, "worktree removed", func() bool { mu.Lock(); defer mu.Unlock(); return removedWTPath == "/ws/demo-feat" })
}

func TestWave3WebAITabAndPendingAskHandoff(t *testing.T) {
	store := newSeededStore()
	panel := New(store, nil)
	defer panel.Release()

	tt := makePanelTester(t, store, panel, 960, 720)
	store.OpenWebAI("gemini", nil, "请分析这段架构代码")
	waitUntil(t, tt, store, "webai tab rendered", func() bool {
		return tt.HasText("Gemini") && tt.HasText("待问内容") && tt.HasText("复制提问")
	})
	if got := tt.Clipboard(); got != "请分析这段架构代码" {
		t.Fatalf("expected ask text copied to clipboard, got %q", got)
	}
	if err := tt.Click("关闭待问提示"); err != nil {
		t.Fatalf("dismiss ask banner: %v", err)
	}
	tt.Frame()
	if tt.HasText("待问内容") {
		t.Fatal("expected pending ask banner dismissed")
	}
}
