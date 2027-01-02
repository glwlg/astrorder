package sidecar

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/ops"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const sampleGoFile = `package main

import "fmt"

func main() {
	fmt.Println("hello astrorder")
}
`

const sampleUnifiedDiff = `diff --git a/src/main.go b/src/main.go
index 1111111..2222222 100644
--- a/src/main.go
+++ b/src/main.go
@@ -1,7 +1,8 @@ package main
 package main
 
 import "fmt"
 
 func main() {
-	fmt.Println("hello world")
+	// Braun ET66 workbench
+	fmt.Println("hello astrorder")
 }
`

const sampleBinaryDiff = `diff --git a/assets/logo.png b/assets/logo.png
index 1111111..2222222 100644
Binary files a/assets/logo.png and b/assets/logo.png differ
`

func newSidecarTestServer(t *testing.T, bbRevision *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/tree":
			dir := r.URL.Query().Get("path")
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(dir, "/docs") {
				_ = json.NewEncoder(w).Encode(api.FileTree{
					Root: dir,
					Items: []api.FileTreeEntry{
						{Name: "guide.md", Path: "/ws/demo/docs/guide.md", IsDir: false, Size: 256},
					},
				})
				return
			}
			srcChildren := []api.FileTreeEntry{
				{Name: "main.go", Path: "/ws/demo/src/main.go", IsDir: false, Size: int64(len(sampleGoFile))},
				{Name: "bin.dat", Path: "/ws/demo/src/bin.dat", IsDir: false, Size: 16},
				{Name: "deck.pptx", Path: "/ws/demo/src/deck.pptx", IsDir: false, Size: 40960},
				{Name: "arch.drawio", Path: "/ws/demo/src/arch.drawio", IsDir: false, Size: 2048},
			}
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: "/ws/demo",
				Items: []api.FileTreeEntry{
					{Name: "src", Path: "/ws/demo/src", IsDir: true, Children: &srcChildren},
					{Name: "docs", Path: "/ws/demo/docs", IsDir: true, Children: nil},
					{Name: "README.md", Path: "/ws/demo/README.md", IsDir: false, Size: 120},
				},
			})

		case "/api/v1/files/raw":
			p := r.URL.Query().Get("path")
			switch {
			case strings.HasSuffix(p, "main.go"):
				_, _ = w.Write([]byte(sampleGoFile))
			case strings.HasSuffix(p, "bin.dat"):
				_, _ = w.Write([]byte{0x00, 0x01, 0x02, 0xFF, 0x00})
			default:
				_, _ = w.Write([]byte("# Demo README\n\n## Quick Start\nHello workbench.\n\n## Architecture\nSeparate file tabs with TOC.\n"))
			}

		case "/api/v1/system/write-file":
			var req struct {
				Path         string `json:"path"`
				Content      string `json:"content"`
				SessionID    string `json:"session_id"`
				ConnectionID string `json:"connection_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "path": req.Path})

		case "/api/v1/files/search":
			q := strings.ToLower(r.URL.Query().Get("q"))
			w.Header().Set("Content-Type", "application/json")
			var items []api.FileTreeEntry
			if strings.Contains("main.go", q) {
				items = append(items, api.FileTreeEntry{Name: "main.go", Path: "/ws/demo/src/main.go"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case "/api/v1/git/status":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.GitStatus{
				Workspace:     "/ws/demo",
				CurrentBranch: "feat/mygo-sidecar",
				ChangedFiles:  4,
				Insertions:    14,
				Deletions:     3,
				Files: []api.GitFile{
					{Path: "src/main.go", Status: "M", Insertions: 2, Deletions: 1},
					{Path: "assets/logo.png", Status: "A", Staged: true, Insertions: 12},
					{Path: "old.txt", Status: "D", Deletions: 2},
					{Path: "empty.txt", Status: "?"},
				},
			})

		case "/api/v1/git/diff-raw":
			fp := r.URL.Query().Get("path")
			switch fp {
			case "src/main.go":
				_, _ = w.Write([]byte(sampleUnifiedDiff))
			case "assets/logo.png":
				_, _ = w.Write([]byte(sampleBinaryDiff))
			case "empty.txt":
				_, _ = w.Write([]byte(""))
			default:
				_, _ = w.Write([]byte(sampleUnifiedDiff))
			}

		case "/api/v1/blackboard":
			ns := r.URL.Query().Get("namespace")
			rev := int32(1)
			if bbRevision != nil {
				rev = bbRevision.Load()
			}
			w.Header().Set("Content-Type", "application/json")
			if ns == "global" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"namespace": "global",
					"count":     1,
					"items": map[string]any{
						"global_rule": "Always keep **Braun ET66** contrast crisp.",
					},
				})
				return
			}
			items := map[string]any{
				"plan":    "## M1 Plan\n- Sidecar with `ui/editor`\n- Lightbox overlay",
				"metrics": map[string]any{"fps": 60, "rev": rev},
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"namespace": ns,
				"count":     len(items),
				"items":     items,
			})

		case "/api/v1/ext/bastion-ssh/sessions":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{
					{
						ID:       "bs-prod-1",
						Title:    "Production Bastion",
						Host:     "prod-01.internal",
						Port:     22,
						Username: "ops",
						State:    "connected",
					},
				},
			})

		case "/api/v1/ext/bastion-ssh/sessions/bs-prod-1/exec":
			var req api.BastionExecRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.BastionExecResult{
				RunID:      "run-1",
				SessionID:  "bs-prod-1",
				OK:         true,
				Command:    req.Command,
				Output:     "bastion-ok: " + req.Command,
				ExitCode:   0,
				DurationMS: 18,
			})

		default:
			http.NotFound(w, r)
		}
	}))
}

func newSeededStore() *state.Store {
	store := state.NewStore()
	// Enable developer/advanced sidecar viewers in the shared sidecar test fixture
	// so feature tests exercise Changes, Blackboard, Browser, Terminal, and WebAI tabs.
	store.SetEnabledPlugins(map[string]bool{
		"git-diff-viewer":       true,
		"git-worktrees-viewer":  true,
		"blackboard-viewer":     true,
		"browser-mirror-viewer": true,
		"xterm-viewer":          true,
		"web-ai-viewer":         true,
	})
	store.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{
				ID:        "sess-1",
				AgentID:   "agy-1",
				Title:     "MyGo Sidecar Test",
				Workspace: "/ws/demo",
				Status:    "idle",
			},
		},
	})
	store.SetActiveSession("agy-1", "sess-1")
	store.OpenSidecar(state.SidecarFiles)
	return store
}

func waitUntil(t *testing.T, tt *ui.Tester, store *state.Store, desc string, cond func() bool) {
	t.Helper()
	ch := make(chan struct{}, 16)
	unsub := store.Subscribe(func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	})
	defer unsub()

	deadline := time.After(3 * time.Second)
	for {
		tt.Frame()
		if cond() {
			return
		}
		select {
		case <-ch:
		case <-time.After(15 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s; visible texts=%v", desc, tt.Texts())
		}
	}
}

func makePanelTester(t *testing.T, store *state.Store, panel *Panel, width, height float32) *ui.Tester {
	t.Helper()
	ui.TakeTurn(t)
	tt := ui.NewTester(func() {
		c := ui.Current()
		store.BindUIContext(c)
		theme.BindWindowTheme(c, store.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Box().Style(style.Grow(1), style.Height(style.Fill))
			panel.View()
		})
	}, width, height)
	t.Cleanup(tt.Close)
	t.Cleanup(func() {
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("mygo 1.0 Untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("mygo 1.0 OwnedWrites violations: %v", ow)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Errorf("mygo 1.0 StaticEffects warnings: %v", se)
		}
		if dm := tt.DisposedMemos(); len(dm) > 0 {
			t.Errorf("mygo 1.0 DisposedMemos warnings: %v", dm)
		}
	})
	return tt
}

func TestSidecarFilesTabAndCodeViewer(t *testing.T) {
	srv := newSidecarTestServer(t, nil)
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)

	var openedMu sync.Mutex
	var openedPath string
	panel.openPathFn = func(p string) error {
		openedMu.Lock()
		openedPath = p
		openedMu.Unlock()
		return nil
	}

	tt := makePanelTester(t, store, panel, 960, 720)
	waitUntil(t, tt, store, "file tree loaded", func() bool {
		return tt.HasText("src") && tt.HasText("README.md") && tt.HasText("docs")
	})

	// Expand pre-populated folder "src".
	if err := tt.Click("src"); err != nil {
		t.Fatalf("click src folder: %v", err)
	}
	tt.Frame()
	if !tt.HasText("main.go") {
		t.Fatalf("expected main.go after expanding src; texts=%v", tt.Texts())
	}

	// Expand lazy folder "docs" -> triggers GetFileTree for subdir.
	if err := tt.Click("docs"); err != nil {
		t.Fatalf("click docs folder: %v", err)
	}
	waitUntil(t, tt, store, "lazy docs subfolder loaded", func() bool {
		return tt.HasText("guide.md")
	})

	// Select main.go -> opens as its own dedicated full-height Sidecar tab right beside the File Tree tab!
	if err := tt.Click("main.go"); err != nil {
		t.Fatalf("click main.go: %v", err)
	}
	waitUntil(t, tt, store, "main.go loaded in dedicated file tab", func() bool {
		return panel.codeState != nil && panel.codeState.Buffer != nil && strings.Contains(panel.codeState.Buffer.String(), "hello astrorder")
	})

	var curTab state.SidecarTab
	store.Read(func(st *state.State) { curTab = st.Sidecar.Tab })
	if curTab != SidecarFileTab("/ws/demo/src/main.go") {
		t.Fatalf("expected dedicated file tab %q, got %q", SidecarFileTab("/ws/demo/src/main.go"), curTab)
	}
	if panel.codeState.ReadOnly {
		t.Error("expected code editor editor.State.ReadOnly = false (editable mode)")
	}
	if panel.codeState.LineNumbers != editor.LineNumbersOn {
		t.Errorf("expected LineNumbersOn, got %v", panel.codeState.LineNumbers)
	}
	if lang := panel.codeState.Buffer.Language(); lang == nil || lang.Name != "Go" {
		t.Fatalf("expected Go syntax highlighting language, got %v", lang)
	}
	if !tt.HasText("可编辑 · Ctrl+S") || !tt.HasText("Go") || !tt.HasText("保存") {
		t.Fatalf("expected editable toolbar & status footer with 可编辑 · Ctrl+S, 保存 & Go; texts=%v", tt.Texts())
	}

	// Edit buffer -> dirty badge ● 未保存 & 还原 appear -> clicking 还原 discards edits.
	edited := strings.Replace(sampleGoFile, "hello astrorder", "hello editable braun", 1)
	panel.codeState.Buffer.Set(edited)
	tt.Frame()
	if !panel.IsCodeDirty() {
		t.Fatal("expected IsCodeDirty() == true after buffer edit")
	}
	if !tt.HasText("● 未保存") || !tt.HasText("还原") {
		t.Fatalf("expected dirty badge ● 未保存 and 还原 button; texts=%v", tt.Texts())
	}
	if err := tt.Click("还原"); err != nil {
		t.Fatalf("click 还原: %v", err)
	}
	tt.Frame()
	if panel.IsCodeDirty() || !strings.Contains(panel.CodeContent(), "hello astrorder") {
		t.Fatalf("expected 还原 to restore original file content; dirty=%v content=%q", panel.IsCodeDirty(), panel.CodeContent())
	}

	// Edit again and click 保存 -> calls WriteFile API, updates baseline, clears dirty, shows toast.
	var savedMu sync.Mutex
	var savedPaths []string
	var savedContents []string
	panel.writeFileFn = func(ctx context.Context, p, content, sid, cid string) error {
		savedMu.Lock()
		savedPaths = append(savedPaths, p)
		savedContents = append(savedContents, content)
		savedMu.Unlock()
		return client.WriteFile(ctx, p, content, sid, cid)
	}
	panel.codeState.Buffer.Set(edited)
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存: %v", err)
	}
	waitUntil(t, tt, store, "file saved and clean", func() bool {
		return !panel.IsCodeDirty() && len(savedPaths) == 1
	})
	savedMu.Lock()
	if savedPaths[0] != "/ws/demo/src/main.go" || savedContents[0] != edited {
		savedMu.Unlock()
		t.Fatalf("unexpected WriteFile payload: path=%q content=%q", savedPaths[0], savedContents[0])
	}
	savedMu.Unlock()

	// Edit a third time and trigger Cmd/Ctrl+S shortcut -> saves immediately!
	edited2 := strings.Replace(edited, "hello editable braun", "hello ctrl-s save", 1)
	panel.codeState.Buffer.Set(edited2)
	tt.Frame()
	if !panel.IsCodeDirty() {
		t.Fatal("expected dirty before Cmd+S")
	}
	tt.Key(ui.Cmd, ui.KeyS)
	waitUntil(t, tt, store, "Cmd+S saved file", func() bool {
		savedMu.Lock()
		n := len(savedPaths)
		savedMu.Unlock()
		return !panel.IsCodeDirty() && n == 2
	})

	// Copy path & Open in OS default app on the dedicated main.go tab.
	if err := tt.Click("复制路径"); err != nil {
		t.Fatalf("click 复制路径: %v", err)
	}
	tt.Frame()
	var toastCount int
	store.Read(func(st *state.State) { toastCount = len(st.Toasts) })
	if toastCount == 0 {
		t.Error("expected toast notification after copying path")
	}
	if err := tt.Click("打开"); err != nil {
		t.Fatalf("click 打开: %v", err)
	}
	tt.Frame()
	openedMu.Lock()
	gotOpen := openedPath
	openedMu.Unlock()
	if gotOpen != "/ws/demo/src/main.go" {
		t.Fatalf("openPathFn called with %q, want /ws/demo/src/main.go", gotOpen)
	}

	// Click "在文件树中定位" -> switches back cleanly to the dedicated full-height File Tree tab!
	if err := tt.Click("在文件树中定位"); err != nil {
		t.Fatalf("click 在文件树中定位: %v", err)
	}
	tt.Frame()
	store.Read(func(st *state.State) { curTab = st.Sidecar.Tab })
	if curTab != state.SidecarFiles {
		t.Fatalf("expected SidecarFiles after 在文件树中定位, got %q", curTab)
	}

	// Click README.md -> opens its own dedicated tab in default Markdown Reading Mode with left 目录 TOC!
	if err := tt.Click("README.md"); err != nil {
		t.Fatalf("click README.md: %v", err)
	}
	waitUntil(t, tt, store, "README.md loaded in reading mode with TOC", func() bool {
		return tt.HasText("目录") && tt.HasText("Quick Start") && tt.HasText("阅读") && tt.HasText("源码")
	})
	// Collapse and restore left TOC outline.
	if err := tt.Click("收起目录"); err != nil {
		t.Fatalf("click 收起目录: %v", err)
	}
	tt.Frame()
	if !tt.HasText("展开目录") || panel.fileDocs["/ws/demo/README.md"].tocOpen.Peek() {
		t.Fatalf("expected TOC collapsed with 展开目录 restore button; texts=%v", tt.Texts())
	}
	if err := tt.Click("展开目录"); err != nil {
		t.Fatalf("click 展开目录: %v", err)
	}
	tt.Frame()
	if !tt.HasText("收起目录") || !panel.fileDocs["/ws/demo/README.md"].tocOpen.Peek() {
		t.Fatalf("expected 目录 restored after 展开目录; texts=%v", tt.Texts())
	}
	// Toggle to 源码 mode -> shows editable ui/editor, then toggle back to 阅读 mode.
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("click 源码: %v", err)
	}
	tt.Frame()
	if !tt.HasText("可编辑 · Ctrl+S") {
		t.Fatalf("expected editable source editor after clicking 源码; texts=%v", tt.Texts())
	}
	if err := tt.Click("阅读"); err != nil {
		t.Fatalf("click 阅读: %v", err)
	}
	tt.Frame()
	if !tt.HasText("目录") {
		t.Fatalf("expected 目录 TOC restored in 阅读 mode; texts=%v", tt.Texts())
	}

	// Switch back to File Tree tab and test binary file tab + search filter.
	if err := tt.Click("在文件树中定位"); err != nil {
		t.Fatalf("click 在文件树中定位 from README.md: %v", err)
	}
	tt.Frame()
	if err := tt.Click("bin.dat"); err != nil {
		t.Fatalf("click bin.dat: %v", err)
	}
	waitUntil(t, tt, store, "binary notice rendered", func() bool {
		return tt.HasText("二进制文件，无法以文本预览")
	})

	// Close bin.dat while active -> automatically switches to previous open tab (README.md), then close README.md -> returns toward File Tree.
	if err := tt.Click("关闭标签·bin.dat"); err != nil {
		t.Fatalf("close bin.dat tab: %v", err)
	}
	tt.Frame()
	if _, exists := panel.fileDocs["/ws/demo/src/bin.dat"]; exists {
		t.Fatal("expected bin.dat fileDoc cleaned up after closing tab")
	}
	if err := tt.Click("关闭标签·README.md"); err != nil {
		t.Fatalf("close README.md tab: %v", err)
	}
	tt.Frame()
	if err := tt.Click("文件 (MyGo Side…)"); err != nil {
		t.Fatalf("switch back to File Tree tab: %v", err)
	}
	tt.Frame()
	panel.fileQuerySig().Set("main")
	tt.Frame()
	if !tt.HasText("main.go") || tt.HasText("README.md") || tt.HasText("docs") {
		t.Fatalf("expected search filter 'main' to show main.go and hide README.md/docs; texts=%v", tt.Texts())
	}
	panel.fileQuerySig().Set("")
	tt.Frame()

	// Verify both Light and Dark theme frames render cleanly.
	for _, dark := range []bool{false, true} {
		store.SetDark(dark)
		tt.SetDark(dark)
		tt.Frame()
		if img := tt.Image(); img == nil || img.Bounds().Empty() {
			t.Fatalf("empty rendered image for Files tab (dark=%v)", dark)
		}
	}
}

func TestSidecarChangesTabSplitAndUnifiedDiff(t *testing.T) {
	srv := newSidecarTestServer(t, nil)
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	tt := makePanelTester(t, store, panel, 1080, 760)
	tt.Frame()

	// Open Changes via "+" Welcome Launcher Menu ("Worktree 工作区")
	if err := tt.Click("新建面板"); err != nil {
		t.Fatalf("click 新建面板: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Worktree 工作区"); err != nil {
		t.Fatalf("click Worktree 工作区 in welcome menu: %v", err)
	}
	waitUntil(t, tt, store, "git status and first diff loaded", func() bool {
		return panel.diffKind == diffKindPatch && panel.diffState != nil && len(panel.diffState.Hunks()) > 0
	})

	// Check changed count badge, branch badge, status badges M/A/D/?.
	for _, want := range []string{"feat/mygo-sidecar", "M", "A", "D", "?", "+2", "-1"} {
		if !tt.HasText(want) {
			t.Errorf("expected text %q in Changes tab; texts=%v", want, tt.Texts())
		}
	}
	if panel.diffState.New.Language() == nil || panel.diffState.New.Language().Name != "Go" {
		t.Fatalf("expected Go syntax highlighting in diff viewer, got %v", panel.diffState.New.Language())
	}
	if panel.diffLayout != editor.DiffUnified {
		t.Fatalf("expected initial diff layout DiffUnified, got %v", panel.diffLayout)
	}

	// Switch to Split diff mode ("分栏") and verify DiffView renders cleanly in Light & Dark themes.
	if err := tt.Click("分栏"); err != nil {
		t.Fatalf("click 分栏: %v", err)
	}
	tt.Frame()
	if panel.diffLayout != editor.DiffSplit || panel.diffState.Layout != editor.DiffSplit {
		t.Fatalf("expected DiffSplit layout, got panel=%v state=%v", panel.diffLayout, panel.diffState.Layout)
	}
	for _, dark := range []bool{false, true} {
		store.SetDark(dark)
		tt.SetDark(dark)
		tt.Frame()
		if img := tt.Image(); img == nil || img.Bounds().Empty() {
			t.Fatalf("empty image in Split diff mode (dark=%v)", dark)
		}
	}

	// Switch back to Unified diff mode ("统一").
	if err := tt.Click("统一"); err != nil {
		t.Fatalf("click 统一: %v", err)
	}
	tt.Frame()
	if panel.diffLayout != editor.DiffUnified || panel.diffState.Layout != editor.DiffUnified {
		t.Fatalf("expected DiffUnified layout, got panel=%v state=%v", panel.diffLayout, panel.diffState.Layout)
	}

	// Select binary changed file -> graceful binary diff state.
	if err := tt.Click("assets/logo.png"); err != nil {
		t.Fatalf("click assets/logo.png: %v", err)
	}
	waitUntil(t, tt, store, "binary diff notice", func() bool {
		return panel.diffKind == diffKindBinary && tt.HasText("二进制文件变更")
	})

	// Select empty diff file -> graceful empty diff state.
	if err := tt.Click("empty.txt"); err != nil {
		t.Fatalf("click empty.txt: %v", err)
	}
	waitUntil(t, tt, store, "empty diff notice", func() bool {
		return panel.diffKind == diffKindEmpty && tt.HasText("暂无文本差异")
	})
}

func TestSidecarBlackboardTabAndMarkdown(t *testing.T) {
	var bbRev atomic.Int32
	bbRev.Store(1)
	srv := newSidecarTestServer(t, &bbRev)
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	tt := makePanelTester(t, store, panel, 960, 720)
	tt.Frame()

	// Open Blackboard via "+" Welcome Launcher Menu.
	if err := tt.Click("新建面板"); err != nil {
		t.Fatalf("click 新建面板: %v", err)
	}
	tt.Frame()
	if err := tt.Click("黑板"); err != nil {
		t.Fatalf("click 黑板 in welcome menu: %v", err)
	}
	waitUntil(t, tt, store, "session blackboard loaded", func() bool {
		return tt.HasText("plan") && tt.HasText("metrics") && tt.HasText("M1 Plan")
	})
	if !tt.HasText("MD") || !tt.HasText("JSON") {
		t.Fatalf("expected MD and JSON metadata badges; texts=%v", tt.Texts())
	}

	// Refresh blackboard after server update.
	bbRev.Store(2)
	if err := tt.Click("刷新黑板"); err != nil {
		t.Fatalf("click 刷新黑板: %v", err)
	}
	waitUntil(t, tt, store, "blackboard refreshed with rev 2", func() bool {
		var ok bool
		store.Read(func(st *state.State) {
			for _, e := range st.Sidecar.Blackboard {
				if e.Key == "metrics" && strings.Contains(e.Value, `"rev": 2`) {
					ok = true
				}
			}
		})
		return ok
	})

	// Switch namespace to "全局" -> fetches global blackboard.
	if err := tt.Click("全局"); err != nil {
		t.Fatalf("click 全局: %v", err)
	}
	waitUntil(t, tt, store, "global blackboard loaded", func() bool {
		return tt.HasText("global_rule") && tt.HasText("Braun ET66")
	})

	// Render in both Light and Dark themes.
	for _, dark := range []bool{false, true} {
		store.SetDark(dark)
		tt.SetDark(dark)
		tt.Frame()
		if img := tt.Image(); img == nil || img.Bounds().Empty() {
			t.Fatalf("empty image in Blackboard tab (dark=%v)", dark)
		}
	}
}

func TestSidecarResizeSplitterAndClose(t *testing.T) {
	store := newSeededStore()
	panel := New(store, nil)
	tt := makePanelTester(t, store, panel, 1100, 720)
	tt.Frame()

	rect, ok := tt.Find("调整侧边栏宽度")
	if !ok {
		t.Fatal("could not find sidecar splitter element")
	}

	// Drag splitter 100px left -> right panel widens by 100px from SidecarDefaultWidth.
	startW := theme.SidecarDefaultWidth
	cx := rect.X + rect.W/2
	cy := rect.Y + rect.H/2
	tt.Press(ui.Point{X: cx, Y: cy}, 0)
	tt.MoveTo(ui.Point{X: cx - 100, Y: cy})
	tt.Release(ui.Point{X: cx - 100, Y: cy})
	tt.Frame()

	var gotW float32
	store.Read(func(st *state.State) { gotW = st.Sidecar.Width })
	if gotW < startW+90 || gotW > startW+110 {
		t.Fatalf("expected width near %.0f after dragging left 100px, got %v", startW+100, gotW)
	}

	// Wide widths (e.g. 1200px) are now freely allowed; extreme values clamp cleanly to [SidecarMinWidth, SidecarMaxWidth].
	store.SetSidecarWidth(1200)
	store.Read(func(st *state.State) { gotW = st.Sidecar.Width })
	if gotW != 1200 {
		t.Fatalf("expected wide width 1200 preserved, got %v", gotW)
	}
	store.SetSidecarWidth(9999)
	store.Read(func(st *state.State) { gotW = st.Sidecar.Width })
	if gotW != theme.SidecarMaxWidth {
		t.Fatalf("expected max clamp %v, got %v", theme.SidecarMaxWidth, gotW)
	}
	store.SetSidecarWidth(100)
	store.Read(func(st *state.State) { gotW = st.Sidecar.Width })
	if gotW != theme.SidecarMinWidth {
		t.Fatalf("expected min clamp %v, got %v", theme.SidecarMinWidth, gotW)
	}

	// Clicking collapse button ("收起工作台") hides Sidecar with 0px footprint.
	if err := tt.Click("收起工作台"); err != nil {
		t.Fatalf("click 收起工作台: %v", err)
	}
	tt.Frame()
	var open bool
	store.Read(func(st *state.State) { open = st.Sidecar.Open })
	if open {
		t.Fatal("expected Sidecar.Open == false after clicking 收起工作台")
	}
	if tt.HasText("文件") || tt.HasText("变更") || tt.HasText("黑板") {
		t.Fatalf("expected no Sidecar UI when closed; texts=%v", tt.Texts())
	}
}

func TestSidecarHeaderDynamicTabsLayoutAtDefaultAndMinWidth(t *testing.T) {
	store := newSeededStore()
	store.OpenSidecar(state.SidecarChanges)
	store.OpenSidecar(state.SidecarBlackboard)
	store.OpenSidecar(state.SidecarFiles)
	store.Update(func(st *state.State) {
		st.Sidecar.GitStatus.ChangedFiles = 4
		st.Sidecar.Blackboard = []api.BlackboardEntry{{Key: "k", Value: "v"}}
	})
	panel := New(store, nil)
	tt := makePanelTester(t, store, panel, 1000, 720)

	for _, w := range []float32{theme.SidecarDefaultWidth, theme.SidecarMinWidth} {
		store.SetSidecarWidth(w)
		tt.Frame()

		closeRect, hasClose := tt.Find("收起工作台")
		if !hasClose || closeRect.W <= 0 {
			t.Fatalf("width=%.0f: expected 收起工作台 button visible, got %+v", w, closeRect)
		}
		if closeRect.X+closeRect.W > 1000.5 {
			t.Fatalf("width=%.0f: 收起工作台 button overflowed viewport: %+v", w, closeRect)
		}
		refreshRect, hasRefresh := tt.Find("刷新")
		if !hasRefresh || refreshRect.X+refreshRect.W > closeRect.X+0.5 {
			t.Fatalf("width=%.0f: 刷新 overlaps 收起工作台: refresh=%+v close=%+v", w, refreshRect, closeRect)
		}
		if plusRect, hasPlus := tt.Find("新建面板"); !hasPlus || plusRect.W <= 0 {
			t.Fatalf("width=%.0f: expected 新建面板 (+) button visible, got %+v", w, plusRect)
		}
	}
}

func TestSidecarHeavyFileAutoPreviewAndRelease(t *testing.T) {
	srv := newSidecarTestServer(t, nil)
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	// SetPluginHost(nil) must be completely safe and never panic.
	panel.SetPluginHost(nil)

	webHost := bridge.NewWebHost()
	pluginHost := plugins_host.New(webHost, client, store)
	panel.SetPluginHost(pluginHost)

	tt := makePanelTester(t, store, panel, 960, 720)
	waitUntil(t, tt, store, "file tree loaded", func() bool {
		return tt.HasText("src")
	})

	// Open empty Preview tab via "+" Welcome Launcher Menu -> shows official heavy viewers launcher.
	if err := tt.Click("新建面板"); err != nil {
		t.Fatalf("click 新建面板: %v", err)
	}
	tt.Frame()
	if err := tt.Click("浏览器"); err != nil {
		t.Fatalf("click 浏览器 in welcome menu: %v", err)
	}
	tt.Frame()
	if !tt.HasText("重型文件与交互预览") || !tt.HasText("流程图与架构图编辑器") {
		t.Fatalf("expected empty preview launcher card; texts=%v", tt.Texts())
	}

	// Return to 文件 (MyGo Side…), expand src, and click heavy file deck.pptx -> auto-switches to SidecarPreview!
	if err := tt.Click("文件 (MyGo Side…)"); err != nil {
		t.Fatalf("click 文件 tab: %v", err)
	}
	tt.Frame()
	if err := tt.Click("src"); err != nil {
		t.Fatalf("click src: %v", err)
	}
	tt.Frame()
	if err := tt.Click("deck.pptx"); err != nil {
		t.Fatalf("click deck.pptx: %v", err)
	}
	tt.Frame()

	var curTab state.SidecarTab
	store.Read(func(st *state.State) { curTab = st.Sidecar.Tab })
	if curTab != state.SidecarPreview {
		t.Fatalf("expected heavy file click to auto-switch to SidecarPreview, got %q", curTab)
	}
	spec, ok := panel.PreviewSpec()
	if !ok || spec.Kind != plugins_host.KindPPTX || spec.Title != "deck.pptx" {
		t.Fatalf("expected PPTX preview spec for deck.pptx, got ok=%v spec=%+v", ok, spec)
	}
	if !tt.HasText("deck.pptx") || !tt.HasText("PPTX 演示文稿") {
		t.Fatalf("expected plugins_host.Host.View to render deck.pptx preview; texts=%v", tt.Texts())
	}

	// Verify previewActive was marked true while viewing SidecarPreview.
	panel.mu.Lock()
	activeWhileViewing := panel.previewActive
	panel.mu.Unlock()
	if !activeWhileViewing {
		t.Fatal("expected previewActive == true while rendering SidecarPreview")
	}

	if outPath := os.Getenv("SIDECAR_AUDIT_PREVIEW_PNG"); outPath != "" {
		if f, err := os.Create(outPath); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// Switching away from SidecarPreview must immediately release WebView2!
	if err := tt.Click("文件 (MyGo Side…)"); err != nil {
		t.Fatalf("switch back to 文件: %v", err)
	}
	tt.Frame()
	panel.mu.Lock()
	activeAfterSwitch := panel.previewActive
	panel.mu.Unlock()
	if activeAfterSwitch {
		t.Fatal("expected previewActive == false immediately after leaving SidecarPreview")
	}

	// Back in full-height File Tree tab, clicking deck.pptx again re-opens SidecarPreview seamlessly!
	if err := tt.Click("deck.pptx"); err != nil {
		t.Fatalf("re-click deck.pptx in file tree: %v", err)
	}
	tt.Frame()
	store.Read(func(st *state.State) { curTab = st.Sidecar.Tab })
	if curTab != state.SidecarPreview {
		t.Fatalf("expected re-clicking deck.pptx to switch back to SidecarPreview, got %q", curTab)
	}

	// Closing Sidecar externally (e.g. shortcut toggle) must immediately release preview on next frame.
	store.ToggleSidecar()
	tt.Frame()
	panel.mu.Lock()
	activeAfterClose := panel.previewActive
	panel.mu.Unlock()
	if activeAfterClose {
		t.Fatal("expected previewActive == false after closing Sidecar")
	}
}

func TestBuildWorkspaceTerminalOptions(t *testing.T) {
	t.Run("windows launches wsl.exe --cd for WSL Linux workspace paths", func(t *testing.T) {
		opts := buildWorkspaceTerminalOptionsForOS("windows", "/home/luwei/workspace/glwlg/astrorder", "", resolveLocalWorkspaceDir)
		wantCmd := []string{"wsl.exe", "--cd", "/home/luwei/workspace/glwlg/astrorder"}
		if len(opts.Command) != len(wantCmd) {
			t.Fatalf("Command = %v, want %v", opts.Command, wantCmd)
		}
		for i := range wantCmd {
			if opts.Command[i] != wantCmd[i] {
				t.Fatalf("Command[%d] = %q, want %q (full=%v)", i, opts.Command[i], wantCmd[i], opts.Command)
			}
		}
		if opts.Dir != "" {
			t.Fatalf("expected empty Windows Dir when launching wsl.exe --cd, got %q", opts.Dir)
		}
		if opts.Theme == nil || opts.DarkTheme == nil || opts.Font.Size <= 0 {
			t.Fatalf("expected valid Braun themes and font size, got %+v", opts)
		}
	})

	t.Run("windows adds -d distro when connectionID is wsl:<distro>", func(t *testing.T) {
		opts := buildWorkspaceTerminalOptionsForOS("windows", "/home/luwei/workspace/glwlg/astrorder", "wsl:Ubuntu-24.04", resolveLocalWorkspaceDir)
		wantCmd := []string{"wsl.exe", "-d", "Ubuntu-24.04", "--cd", "/home/luwei/workspace/glwlg/astrorder"}
		if len(opts.Command) != len(wantCmd) {
			t.Fatalf("Command = %v, want %v", opts.Command, wantCmd)
		}
		for i := range wantCmd {
			if opts.Command[i] != wantCmd[i] {
				t.Fatalf("Command[%d] = %q, want %q (full=%v)", i, opts.Command[i], wantCmd[i], opts.Command)
			}
		}
		if opts.Dir != "" {
			t.Fatalf("expected empty Dir for wsl.exe command, got %q", opts.Dir)
		}
	})

	t.Run("windows uses Dir with default shell for local Windows directories", func(t *testing.T) {
		for _, ws := range []string{`C:\Users\luwei\repo`, `P:\DevApp\Astrorder`, `\\server\share\proj`} {
			opts := buildWorkspaceTerminalOptionsForOS("windows", ws, "local", resolveLocalWorkspaceDir)
			if len(opts.Command) != 0 {
				t.Fatalf("workspace %q: expected default shell (nil Command), got %v", ws, opts.Command)
			}
			if opts.Dir != ws {
				t.Fatalf("workspace %q: Dir = %q, want %q", ws, opts.Dir, ws)
			}
		}
	})

	t.Run("linux and darwin launch default shell with resolved local workspace Dir", func(t *testing.T) {
		tmpDir := t.TempDir()
		for _, goos := range []string{"linux", "darwin"} {
			opts := buildWorkspaceTerminalOptionsForOS(goos, tmpDir, "", resolveLocalWorkspaceDir)
			if len(opts.Command) != 0 {
				t.Fatalf("%s: expected default shell (nil Command), got %v", goos, opts.Command)
			}
			if opts.Dir != tmpDir {
				t.Fatalf("%s: Dir = %q, want %q", goos, opts.Dir, tmpDir)
			}

			missing := buildWorkspaceTerminalOptionsForOS(goos, filepath.Join(tmpDir, "does-not-exist"), "", resolveLocalWorkspaceDir)
			if len(missing.Command) != 0 || missing.Dir != "" {
				t.Fatalf("%s missing dir: expected empty Command & Dir, got cmd=%v dir=%q", goos, missing.Command, missing.Dir)
			}
		}
	})

	t.Run("buildWorkspaceTerminalOptions wrapper and shellCdCommand helper", func(t *testing.T) {
		tmpDir := t.TempDir()
		opts := buildWorkspaceTerminalOptions(tmpDir, "")
		if opts.Theme == nil || opts.DarkTheme == nil {
			t.Fatal("expected non-nil light and dark Braun terminal themes")
		}
		if got := shellCdCommand("/ws/demo"); got != "cd /ws/demo" {
			t.Fatalf("shellCdCommand(/ws/demo) = %q, want %q", got, "cd /ws/demo")
		}
		if got := shellCdCommand("/ws/my demo"); got != `cd "/ws/my demo"` {
			t.Fatalf("shellCdCommand(/ws/my demo) = %q, want %q", got, `cd "/ws/my demo"`)
		}
	})
}

func TestSidecarTerminalDecoupledFromBastionAndAutoStart(t *testing.T) {
	// Dedicated test server with active Bastion SSH sessions (including 10.20.10.189)
	// to prove Workspace Terminal (终端) NEVER fetches, lists, or mentions Bastion SSH!
	var bastionHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/ext/bastion-ssh/") {
			bastionHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{
					{
						ID:       "bs-prod-189",
						Title:    "Production Bastion",
						Host:     "10.20.10.189",
						Port:     22,
						Username: "ops",
						State:    "connected",
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	// Ensure headless appReady=false never spawns a shell on startup or on 终端 tab click.
	var localRanMu sync.Mutex
	var localRan []string
	panel.mu.Lock()
	panel.termState.runLocalCmdFn = func(_ context.Context, dir, cmd string) (string, int, error) {
		localRanMu.Lock()
		localRan = append(localRan, dir+"|"+cmd)
		localRanMu.Unlock()
		return "local-out: " + cmd, 0, nil
	}
	panel.mu.Unlock()

	assertNoBastionLeak := func(stage string, texts []string) {
		t.Helper()
		forbidden := []string{
			"Bastion",
			"bastion",
			"前往 Bastion SSH",
			"10.20.10.189",
			"prod-01.internal",
			"执行目标",
			"本机命令",
			"刷新会话",
			"远程命令",
		}
		for _, txt := range texts {
			for _, bad := range forbidden {
				if strings.Contains(txt, bad) {
					t.Fatalf("%s: Sidecar 终端 UI leaked forbidden Bastion text %q inside %q (all texts=%v)", stage, bad, txt, texts)
				}
			}
		}
		if hits := bastionHits.Load(); hits != 0 {
			t.Fatalf("%s: Sidecar 终端 unexpectedly hit Bastion SSH API %d times", stage, hits)
		}
	}

	tt := makePanelTester(t, store, panel, 960, 720)
	tt.Frame()

	// On startup (SidecarFiles), terminal must NOT be initialized or started.
	panel.mu.Lock()
	if panel.termState.term != nil || panel.termState.started || panel.termState.starting {
		panel.mu.Unlock()
		t.Fatal("expected zero terminal initialization on startup before clicking 终端 tab")
	}
	panel.mu.Unlock()

	// Open 终端 via "+" Welcome Launcher Menu -> renders local-workspace-only fallback with ZERO Bastion coupling.
	if err := tt.Click("新建面板"); err != nil {
		t.Fatalf("click 新建面板: %v", err)
	}
	tt.Frame()
	if err := tt.Click("终端"); err != nil {
		t.Fatalf("click 终端 in welcome menu: %v", err)
	}
	tt.Frame()
	time.Sleep(40 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("工作区终端") || !tt.HasText("打开终端") || !tt.HasText("复制 cd") {
		t.Fatalf("expected 工作区终端 card with 打开终端 & 复制 cd; texts=%v", tt.Texts())
	}
	assertNoBastionLeak("initial headless terminal tab", tt.Texts())

	// Still zero native PTY spawned in headless ui.NewTester (!mygo.App.IsReady()).
	panel.mu.Lock()
	if panel.termState.term != nil || panel.termState.started {
		panel.mu.Unlock()
		t.Fatal("expected zero native PTY spawned in headless ui.NewTester")
	}
	panel.mu.Unlock()

	// Clicking 打开终端 in headless mode degrades gracefully without panicking or spawning a shell.
	if err := tt.Click("打开终端"); err != nil {
		t.Fatalf("click 打开终端: %v", err)
	}
	tt.Frame()
	if !tt.HasText("离线回退") {
		t.Fatalf("expected graceful headless status badge 离线回退; texts=%v", tt.Texts())
	}
	assertNoBastionLeak("after headless 打开终端", tt.Texts())

	// Execute a local workspace command directly without any Bastion/target selector.
	panel.termCmdInputSig().Set("git status -s")
	tt.Frame()
	if err := tt.Click("执行"); err != nil {
		t.Fatalf("click 执行 for local command: %v", err)
	}
	waitUntil(t, tt, store, "local fallback command output rendered", func() bool {
		return tt.HasText("local-out: git status -s")
	})
	localRanMu.Lock()
	ranCopy := append([]string(nil), localRan...)
	localRanMu.Unlock()
	if len(ranCopy) != 1 || !strings.HasSuffix(ranCopy[0], "|git status -s") {
		t.Fatalf("expected local command invoked once, got %v", ranCopy)
	}
	assertNoBastionLeak("after local quick command", tt.Texts())

	// Copy cd pushes toast cleanly.
	if err := tt.Click("复制 cd"); err != nil {
		t.Fatalf("click 复制 cd: %v", err)
	}
	tt.Frame()

	// Clicking Sidecar top header refresh button on 终端 must NEVER query Bastion SSH.
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("click 刷新 on terminal tab: %v", err)
	}
	tt.Frame()
	assertNoBastionLeak("after header 刷新", tt.Texts())

	if outPath := os.Getenv("SIDECAR_AUDIT_TERMINAL_PNG"); outPath != "" {
		if f, err := os.Create(outPath); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// Verify graceful fallback when appReady==true but libghostty-vt is missing (no panic, no hang, no Bastion).
	t.Setenv("MYGO_GHOSTTY_VT", "/nonexistent/libghostty-vt-missing.so")
	panel.mu.Lock()
	panel.termState.appReadyFn = func() bool { return true }
	panel.termState.libChecked = false
	panel.termState.loadErr = ""
	panel.mu.Unlock()
	panel.localRev().Bump()
	tt.Frame()
	if !tt.HasText("快速模式") {
		t.Fatalf("expected 快速模式 fallback badge when libghostty-vt is missing; texts=%v", tt.Texts())
	}
	assertNoBastionLeak("missing libghostty-vt fallback", tt.Texts())

	// Verify auto-start triggers automatically (zero extra click!) when appReady==true and ghostty lib is present.
	autoStarted := make(chan terminal.Options, 1)
	panel.mu.Lock()
	panel.termState.libChecked = false
	panel.termState.libAvailable = false
	panel.termState.started = false
	panel.termState.starting = false
	panel.termState.loadErr = ""
	panel.termState.hasGhosttyFn = func() (string, bool) {
		return "/fake/libghostty-vt.so", true
	}
	panel.termState.newTerminalFn = func(opts terminal.Options) (*terminal.Terminal, error) {
		select {
		case autoStarted <- opts:
		default:
		}
		return nil, context.Canceled // exercise error recovery without requiring real libghostty-vt binary
	}
	panel.mu.Unlock()
	panel.localRev().Bump()
	tt.Frame()

	select {
	case gotOpts := <-autoStarted:
		if gotOpts.Theme == nil || gotOpts.DarkTheme == nil {
			t.Fatalf("expected Braun light/dark themes on auto-started terminal, got %+v", gotOpts)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected native terminal to auto-start automatically when appReady && hasLocalGhosttyLib without extra click")
	}

	// Render both Light and Dark themes cleanly.
	for _, dark := range []bool{false, true} {
		store.SetDark(dark)
		tt.SetDark(dark)
		tt.Frame()
		assertNoBastionLeak("light/dark render", tt.Texts())
		if img := tt.Image(); img == nil || img.Bounds().Empty() {
			t.Fatalf("empty image in Terminal tab (dark=%v)", dark)
		}
	}
}

func TestSidecarWelcomeMenuDynamicTabsAndDevPlugins(t *testing.T) {
	srv := newSidecarTestServer(t, nil)
	defer srv.Close()

	store := newSeededStore()
	store.Update(func(st *state.State) {
		st.Sidecar.Open = true
		st.Sidecar.Tab = state.SidecarWelcome
		st.Sidecar.OpenTabs = nil
		st.Sidecar.Width = 540
		st.Sidecar.GitStatus.ChangedFiles = 3
		st.EnabledPlugins["workspace-noosphere"] = true
		st.EnabledPlugins["memory-viewer"] = true
		st.EnabledPlugins["bastion-ssh"] = true
		st.EnabledPlugins["colab-compute"] = true
		st.EnabledPlugins["gitlab-ci-viewer"] = true
		st.EnabledPlugins["dbx-viewer"] = true
	})
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	opsPage := ops.NewPage(store, client, ops.Callbacks{})
	panel := New(store, client)
	panel.SetOpsPage(opsPage)
	defer panel.Release()

	tt := makePanelTester(t, store, panel, 1100, 760)
	tt.Frame()

	// Freshly opened Sidecar shows centered Welcome Launcher Menu + Recommended Workspace (1:1 SidecarWelcomeMenu.tsx).
	for _, want := range []string{"AI 网页台", "黑板", "知识记忆", "文件", "Worktree 工作区", "SSH 桥接", "Colab 算力台", "GitLab CI 流水线", "消息通道 (微信/钉钉/TG)", "网页哨兵", "浏览器", "终端", "数据库", "推荐工作区"} {
		if !tt.HasText(want) {
			t.Fatalf("Sidecar Welcome Menu missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Clicking 网页哨兵 opens it as an active closable tab inside the Sidecar top bar.
	if err := tt.Click("网页哨兵"); err != nil {
		t.Fatalf("click 网页哨兵 in welcome menu: %v", err)
	}
	tt.Frame()
	var open bool
	var tab state.SidecarTab
	var width float32
	store.Read(func(st *state.State) {
		open = st.Sidecar.Open
		tab = st.Sidecar.Tab
		width = st.Sidecar.Width
	})
	if !open || tab != SidecarSentinel || width < sidecarDevPluginMinWidth {
		t.Fatalf("expected Sidecar open on sentinel with width>=520, got open=%v tab=%q width=%.0f", open, tab, width)
	}
	if !tt.HasText("网页哨兵") {
		t.Fatalf("expected 网页哨兵 tab header; texts=%v", tt.Texts())
	}

	// Cycle through the other developer plugins via "+" New Panel -> Welcome Menu without panic.
	for _, tc := range []struct {
		label string
		tab   state.SidecarTab
	}{
		{"SSH 桥接", SidecarBastion},
		{"Colab 算力台", SidecarColab},
		{"GitLab CI 流水线", SidecarGitLab},
		{"数据库", SidecarDBX},
	} {
		if err := tt.Click("新建面板"); err != nil {
			t.Fatalf("click 新建面板 before %q: %v", tc.label, err)
		}
		tt.Frame()
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click welcome item %q: %v", tc.label, err)
		}
		tt.Frame()
		store.Read(func(st *state.State) {
			open = st.Sidecar.Open
			tab = st.Sidecar.Tab
		})
		if !open || tab != tc.tab {
			t.Fatalf("after clicking %q: open=%v tab=%q, want open=true tab=%q", tc.label, open, tab, tc.tab)
		}
	}

	// Closing a tab via its "×" button removes it cleanly; closing all tabs falls back to Welcome Menu.
	for _, closeLbl := range []string{"关闭标签·数据库", "关闭标签·GitLab CI", "关闭标签·Colab 算力台", "关闭标签·SSH 桥接", "关闭标签·网页哨兵"} {
		if err := tt.Click(closeLbl); err != nil {
			t.Fatalf("click %q: %v", closeLbl, err)
		}
		tt.Frame()
	}
	store.Read(func(st *state.State) {
		open = st.Sidecar.Open
		tab = st.Sidecar.Tab
	})
	if !open || tab != state.SidecarWelcome {
		t.Fatalf("after closing last tab: open=%v tab=%q, want open=true tab=\"\"", open, tab)
	}
	if !tt.HasText("推荐工作区") {
		t.Fatalf("expected Welcome Launcher Menu restored after closing last tab; texts=%v", tt.Texts())
	}

	// Clicking Recommended Workspace opens 文件 tab directly + verify inline + 新建文件 calls WriteFile.
	if err := tt.Click("推荐工作区·打开文件"); err != nil {
		t.Fatalf("click 推荐工作区·打开文件: %v", err)
	}
	tt.Frame()
	if err := tt.Click("新建文件"); err != nil {
		t.Fatalf("click 新建文件: %v", err)
	}
	panel.newFilePathSig().Set("notes/polish.md")
	tt.Frame()
	var createdPath string
	panel.writeFileFn = func(ctx context.Context, p, content, sid, cid string) error {
		createdPath = p
		return client.WriteFile(ctx, p, content, sid, cid)
	}
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("click 创建: %v", err)
	}
	waitUntil(t, tt, store, "new file created", func() bool {
		return createdPath == "/ws/demo/notes/polish.md"
	})
}

func TestSidecarDBXEmbeddedHostRefreshAndRelease(t *testing.T) {
	srv := newSidecarTestServer(t, nil)
	defer srv.Close()

	store := newSeededStore()
	store.Update(func(st *state.State) {
		st.Sidecar.Open = true
		st.Sidecar.Tab = state.SidecarWelcome
		st.Sidecar.OpenTabs = nil
		st.Sidecar.Width = 480
		st.EnabledPlugins["dbx-viewer"] = true
	})
	client := api.NewClientWithHTTP(srv.URL, "dbx-test-tok", srv.Client())
	webHost := bridge.NewWebHost()
	pluginHost := plugins_host.New(webHost, client, store)
	opsPage := ops.NewPage(store, client, ops.Callbacks{})

	panel := New(store, client)
	panel.SetPluginHost(pluginHost)
	panel.SetOpsPage(opsPage)
	defer panel.Release()

	tt := makePanelTester(t, store, panel, 1100, 760)
	tt.Frame()

	// Click "数据库" in Welcome Menu -> mounts real embedded plugins_host targeting /api/v1/plugins/dbx/.
	if err := tt.Click("数据库"); err != nil {
		t.Fatalf("click 数据库 in welcome menu: %v", err)
	}
	tt.Frame()

	var curTab state.SidecarTab
	var curW float32
	store.Read(func(st *state.State) {
		curTab = st.Sidecar.Tab
		curW = st.Sidecar.Width
	})
	if curTab != SidecarDBX {
		t.Fatalf("expected SidecarDBX active, got %q", curTab)
	}
	if curW < sidecarPreviewMinWidth {
		t.Fatalf("expected SidecarDBX to widen to >=%.0f, got %.0f", sidecarPreviewMinWidth, curW)
	}

	// Must render real DBX plugins_host targeting /api/v1/plugins/dbx/, NOT any fake Go SQL form!
	if !tt.HasText("DBX 数据库工作台") {
		t.Fatalf("expected plugins_host DBX title 'DBX 数据库工作台'; texts=%v", tt.Texts())
	}
	resolvedDBX := pluginHost.ResolveTargetURL(DBXViewerSpec())
	if !strings.HasPrefix(resolvedDBX, srv.URL+"/api/v1/plugins/dbx/") || !strings.Contains(resolvedDBX, "token=dbx-test-tok") {
		t.Fatalf("unexpected resolved DBX URL: %q", resolvedDBX)
	}
	// Raw token must never leak in rendered UI text.
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "dbx-test-tok") {
			t.Fatalf("DBX auth token leaked in rendered UI: %q", txt)
		}
	}

	// previewActive must stay true while SidecarDBX is active.
	panel.mu.Lock()
	activeOnDBX := panel.previewActive
	panel.mu.Unlock()
	if !activeOnDBX {
		t.Fatal("expected previewActive == true while SidecarDBX is mounted")
	}

	// Sidecar top header refresh button is visible on SidecarDBX and triggers refresh without panic.
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("click 刷新 on SidecarDBX: %v", err)
	}
	tt.Frame()

	// Switching to another tab (文件) must immediately release the embedded WebView!
	panel.OpenTab(state.SidecarFiles)
	tt.Frame()
	panel.mu.Lock()
	activeAfterSwitch := panel.previewActive
	panel.mu.Unlock()
	if activeAfterSwitch {
		t.Fatal("expected previewActive == false immediately after switching away from SidecarDBX")
	}

	// Re-open SidecarDBX -> previewActive == true again; closing the tab via "×" releases immediately!
	panel.OpenTab(SidecarDBX)
	tt.Frame()
	panel.mu.Lock()
	reopenedActive := panel.previewActive
	panel.mu.Unlock()
	if !reopenedActive {
		t.Fatal("expected previewActive == true after reopening SidecarDBX")
	}
	if err := tt.Click("关闭标签·数据库"); err != nil {
		t.Fatalf("click 关闭标签·数据库: %v", err)
	}
	tt.Frame()
	panel.mu.Lock()
	activeAfterTabClose := panel.previewActive
	panel.mu.Unlock()
	if activeAfterTabClose {
		t.Fatal("expected previewActive == false after closing 数据库 tab")
	}

	// Re-open SidecarDBX and close Sidecar externally -> releases immediately on next frame.
	panel.OpenTab(SidecarDBX)
	tt.Frame()
	store.ToggleSidecar()
	tt.Frame()
	panel.mu.Lock()
	activeAfterSidecarClose := panel.previewActive
	panel.mu.Unlock()
	if activeAfterSidecarClose {
		t.Fatal("expected previewActive == false after closing Sidecar while on SidecarDBX")
	}
}

func makeSidecarDemoPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 252, G: 252, B: 250, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	cx, cy := float64(w)/2, float64(h)/2
	ring := color.RGBA{R: 210, G: 216, B: 226, A: 255}
	for _, layer := range []struct {
		dy float64
		rx float64
		ry float64
	}{
		{-float64(h) * 0.24, float64(w) * 0.24, float64(h) * 0.10},
		{-float64(h) * 0.05, float64(w) * 0.36, float64(h) * 0.15},
		{float64(h) * 0.13, float64(w) * 0.30, float64(h) * 0.12},
		{float64(h) * 0.27, float64(w) * 0.20, float64(h) * 0.08},
	} {
		for deg := 0; deg < 360; deg++ {
			rad := float64(deg) * math.Pi / 180
			px := int(cx + math.Cos(rad)*layer.rx)
			py := int(cy + layer.dy + math.Sin(rad)*layer.ry)
			if px >= 0 && px < w && py >= 0 && py < h {
				img.SetRGBA(px, py, ring)
			}
		}
	}
	palette := []color.RGBA{
		{R: 245, G: 158, B: 11, A: 255},
		{R: 37, G: 99, B: 235, A: 255},
		{R: 16, G: 185, B: 129, A: 255},
		{R: 124, G: 58, B: 237, A: 255},
	}
	for i := 0; i < 36; i++ {
		ang := float64(i) * (2 * math.Pi / 36)
		rx := float64(w) * (0.12 + 0.22*float64(i%3)/2.0)
		ry := float64(h) * (0.06 + 0.13*float64(i%3)/2.0)
		dy := float64((i%4)-1) * float64(h) * 0.13
		nx := int(cx + math.Cos(ang)*rx)
		ny := int(cy + dy + math.Sin(ang)*ry)
		col := palette[i%len(palette)]
		for yy := ny - 5; yy <= ny+5; yy++ {
			for xx := nx - 5; xx <= nx+5; xx++ {
				if (xx-nx)*(xx-nx)+(yy-ny)*(yy-ny) <= 25 && xx >= 0 && xx < w && yy >= 0 && yy < h {
					img.SetRGBA(xx, yy, col)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestSidecarNativeImageViewerPNGDecodeZoomAndLightbox(t *testing.T) {
	demoPNG := makeSidecarDemoPNG(t, 640, 400)
	var rawFetches atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/raw":
			rawFetches.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(demoPNG)
		case "/api/v1/files/tree":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: "/ws/demo",
				Items: []api.FileTreeEntry{
					{Name: "constellation_87nodes_light.png", Path: "/ws/demo/snapshots/constellation_87nodes_light.png", IsDir: false, Size: int64(len(demoPNG))},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	store.SetSidecarWidth(620)
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	var lbMu sync.Mutex
	var lbOpened []state.LightboxImage
	panel.SetOnOpenLightbox(func(imgs []state.LightboxImage, idx int) {
		lbMu.Lock()
		lbOpened = append([]state.LightboxImage(nil), imgs...)
		lbMu.Unlock()
		store.OpenLightbox(imgs, idx)
	})

	var openedPath string
	panel.openPathFn = func(p string) error {
		openedPath = p
		return nil
	}

	const imgPath = "/ws/demo/snapshots/constellation_87nodes_light.png"
	panel.OpenFile(imgPath)

	tt := makePanelTester(t, store, panel, 1440, 900)
	waitUntil(t, tt, store, "native PNG decoded in Sidecar Image Viewer", func() bool {
		panel.mu.Lock()
		entry := panel.imageCache[imgPath]
		panel.mu.Unlock()
		return entry != nil && entry.bmp != nil && tt.HasText("640×400")
	})

	// CRITICAL: MUST NEVER display "二进制文件，无法以文本预览"!
	if tt.HasText("二进制文件，无法以文本预览") {
		t.Fatalf("PNG file must render in native Image Viewer, NOT binary text fallback; texts=%v", tt.Texts())
	}

	// Verify metadata badge, zoom controls, format footer, and cached bitmap dimensions.
	for _, want := range []string{"constellation_87nodes_light.png", "640×400", "适应", "PNG", "640 × 400 px", "适应窗口"} {
		if !tt.HasText(want) {
			t.Fatalf("Sidecar Image Viewer missing %q; texts=%v", want, tt.Texts())
		}
	}
	if got := rawFetches.Load(); got != 1 {
		t.Fatalf("expected exactly 1 ReadFileBytes fetch (cached per filePath), got %d", got)
	}
	// Render additional frames and verify zero re-fetches / zero re-decodes!
	tt.Frame()
	tt.Frame()
	if got := rawFetches.Load(); got != 1 {
		t.Fatalf("cached image re-fetched unexpectedly: got %d fetches", got)
	}

	// Capture 1440x900 visual audit snapshot when requested.
	if outPath := os.Getenv("AUDIT_SIDECAR_IMAGE_PNG"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir snapshot dir: %v", err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create snapshot %s: %v", outPath, err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatalf("encode snapshot: %v", err)
		}
		_ = f.Close()
	}

	// Verify zoom controls (+ -> 125%, - -> 100%, 适应 -> 适应窗口).
	if err := tt.Click("放大"); err != nil {
		t.Fatalf("click 放大: %v", err)
	}
	tt.Frame()
	if !tt.HasText("125%") || !tt.HasText("缩放 125%") {
		t.Fatalf("expected 125%% after clicking 放大; texts=%v", tt.Texts())
	}
	if err := tt.Click("缩小"); err != nil {
		t.Fatalf("click 缩小: %v", err)
	}
	tt.Frame()
	if !tt.HasText("100%") {
		t.Fatalf("expected 100%% after clicking 缩小; texts=%v", tt.Texts())
	}
	if err := tt.Click("适应"); err != nil {
		t.Fatalf("click 适应: %v", err)
	}
	tt.Frame()
	if !tt.HasText("适应窗口") {
		t.Fatalf("expected 适应窗口 after clicking 适应; texts=%v", tt.Texts())
	}

	// Clicking the preview image opens full-screen Lightbox!
	if err := tt.Click("图片预览 constellation_87nodes_light.png"); err != nil {
		t.Fatalf("click image preview frame: %v", err)
	}
	tt.Frame()
	lbMu.Lock()
	lbCount := len(lbOpened)
	lbMu.Unlock()
	if lbCount != 1 {
		t.Fatalf("expected Lightbox opened with 1 image when clicking preview, got %d", lbCount)
	}

	// Verify Copy Path, Open, Reload, and Locate in File Tree buttons!
	if err := tt.Click("复制路径"); err != nil {
		t.Fatalf("click 复制路径: %v", err)
	}
	if err := tt.Click("打开"); err != nil {
		t.Fatalf("click 打开: %v", err)
	}
	if openedPath != imgPath {
		t.Fatalf("openPathFn = %q, want %q", openedPath, imgPath)
	}
	if err := tt.Click("重新加载"); err != nil {
		t.Fatalf("click 重新加载: %v", err)
	}
	waitUntil(t, tt, store, "image reloaded", func() bool {
		return rawFetches.Load() >= 2
	})
	if err := tt.Click("在文件树中定位"); err != nil {
		t.Fatalf("click 在文件树中定位: %v", err)
	}
	tt.Frame()
	var curTab state.SidecarTab
	store.Read(func(st *state.State) { curTab = st.Sidecar.Tab })
	if curTab != state.SidecarFiles {
		t.Fatalf("expected SidecarFiles after 在文件树中定位, got %q", curTab)
	}
}

func TestSidecarLineJumpInlinePreviewDBXHandoffAndSessionGuard(t *testing.T) {
	t.Run("splitFilePathAndLine handles Unix, Windows, #L ranges and :line:col", func(t *testing.T) {
		cases := []struct {
			in      string
			path    string
			start   int
			endLine int
		}{
			{"/ws/demo/src/main.go#L5-L7", "/ws/demo/src/main.go", 5, 7},
			{"/ws/demo/src/main.go#L6", "/ws/demo/src/main.go", 6, 6},
			{"/ws/demo/src/main.go:4:2", "/ws/demo/src/main.go", 4, 4},
			{"C:\\ws\\demo\\main.go:10-14", "C:\\ws\\demo\\main.go", 10, 14},
			{"/ws/demo/src/main.go", "/ws/demo/src/main.go", 0, 0},
		}
		for _, tc := range cases {
			p, s, e := splitFilePathAndLine(tc.in)
			if p != tc.path || s != tc.start || e != tc.endLine {
				t.Fatalf("splitFilePathAndLine(%q) = (%q,%d,%d), want (%q,%d,%d)", tc.in, p, s, e, tc.path, tc.start, tc.endLine)
			}
		}
	})

	t.Run("OpenFile with #L5-L7 jumps editor cursor and highlights target line range", func(t *testing.T) {
		srv := newSidecarTestServer(t, nil)
		defer srv.Close()
		store := newSeededStore()
		client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		panel := New(store, client)

		panel.OpenFile("/ws/demo/src/main.go#L5-L7")
		tt := makePanelTester(t, store, panel, 960, 720)
		waitUntil(t, tt, store, "main.go loaded with line highlight", func() bool {
			doc := panel.fileDocs["/ws/demo/src/main.go"]
			return doc != nil && doc.editorState != nil && len(doc.editorState.LineBackgrounds) == 1
		})

		doc := panel.fileDocs["/ws/demo/src/main.go"]
		curLine := doc.editorState.CursorPos().Line
		bgs := append([]editor.LineBackground(nil), doc.editorState.LineBackgrounds...)

		if curLine != 4 {
			t.Fatalf("expected 0-based cursor line 4 for #L5-L7, got %d", curLine)
		}
		if len(bgs) != 1 || bgs[0].First != 4 || bgs[0].Last != 6 {
			t.Fatalf("unexpected LineBackgrounds: %+v, want First=4 Last=6", bgs)
		}

		// Also verify cross-package QueuePendingLineJump (used by Chat -> Sidecar without mutating SelectedFilePath).
		QueuePendingLineJump("src/main.go", 3, 5)
		panel.OpenFile("/ws/demo/src/main.go")
		tt.Frame()
		tt.Frame()
		doc = panel.fileDocs["/ws/demo/src/main.go"]
		if doc.editorState.CursorPos().Line != 2 {
			t.Fatalf("expected 0-based cursor line 2 after QueuePendingLineJump, got %d", doc.editorState.CursorPos().Line)
		}
		if len(doc.editorState.LineBackgrounds) != 1 || doc.editorState.LineBackgrounds[0].First != 2 || doc.editorState.LineBackgrounds[0].Last != 4 {
			t.Fatalf("unexpected LineBackgrounds after QueuePendingLineJump: %+v", doc.editorState.LineBackgrounds)
		}
	})

	t.Run("OpenInlinePreview renders Mermaid/HTML card with source toggle and OpenDBXWithSQL shows handoff banner", func(t *testing.T) {
		srv := newSidecarTestServer(t, nil)
		defer srv.Close()
		store := newSeededStore()
		client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		panel := New(store, client)
		tt := makePanelTester(t, store, panel, 960, 720)

		panel.OpenInlinePreview("mermaid", "订单状态图", "flowchart TD\nA-->B")
		tt.Frame()
		tt.Frame()
		if !tt.HasText("订单状态图") || !tt.HasText("源码") {
			t.Fatalf("expected inline preview header and source toggle; texts=%v", tt.Texts())
		}
		if err := tt.Click("源码"); err != nil {
			t.Fatalf("click 源码: %v", err)
		}
		tt.Frame()
		if !tt.HasText("flowchart TD") {
			t.Fatalf("expected inline source content after toggling 源码; texts=%v", tt.Texts())
		}

		panel.OpenDBXWithSQL("select_orders.sql", "SELECT * FROM orders LIMIT 10;")
		tt.Frame()
		tt.Frame()
		if !tt.HasText("select_orders.sql") || !tt.HasText("SELECT * FROM orders LIMIT 10;") || !tt.HasText("复制 SQL") {
			t.Fatalf("expected DBX SQL handoff banner; texts=%v", tt.Texts())
		}
	})

	t.Run("stale async file/changes response after session switch does not overwrite new session state", func(t *testing.T) {
		releaseOld := make(chan struct{})
		oldReqStarted := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/files/tree" {
				if strings.Contains(r.URL.RawQuery, "ws-one") {
					select {
					case oldReqStarted <- struct{}{}:
					default:
					}
					<-releaseOld
					_ = json.NewEncoder(w).Encode(api.FileTree{
						Root:  "/ws-one",
						Items: []api.FileTreeEntry{{Name: "stale_from_sess1.go", Path: "/ws-one/stale_from_sess1.go"}},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(api.FileTree{
					Root:  "/ws-two",
					Items: []api.FileTreeEntry{{Name: "fresh_from_sess2.go", Path: "/ws-two/fresh_from_sess2.go"}},
				})
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseOld) }) }
		defer release()

		store := state.NewStore()
		store.ApplyBootstrap(api.BootstrapPayload{
			Sessions: []api.Session{
				{ID: "s1", AgentID: "a1", Title: "S1", Workspace: "/ws-one"},
				{ID: "s2", AgentID: "a1", Title: "S2", Workspace: "/ws-two"},
			},
		})
		store.SetActiveSession("a1", "s1")
		store.OpenSidecar(state.SidecarFiles)

		panel := New(store, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()))
		tt := makePanelTester(t, store, panel, 900, 680)
		tt.Frame()

		select {
		case <-oldReqStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for s1 tree fetch")
		}

		// Switch to session 2 BEFORE session 1's HTTP response arrives.
		store.SetActiveSession("a1", "s2")
		store.OpenSidecar(state.SidecarFiles)
		tt.Frame()
		waitUntil(t, tt, store, "s2 tree loaded", func() bool {
			return tt.HasText("fresh_from_sess2.go")
		})

		// Now release stale s1 response and confirm it does NOT overwrite s2's tree!
		release()
		time.Sleep(80 * time.Millisecond)
		tt.Frame()
		if tt.HasText("stale_from_sess1.go") || !tt.HasText("fresh_from_sess2.go") {
			t.Fatalf("stale s1 response overwrote s2 sidecar state; texts=%v", tt.Texts())
		}
	})
}

func TestSidecarWelcomeMenuRespectsCuratedDefaults(t *testing.T) {
	store := state.NewStore()
	store.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{ID: "s-fresh", AgentID: "a1", Title: "Fresh Session", Workspace: "/ws/fresh"},
		},
	})
	store.SetActiveSession("a1", "s-fresh")
	store.ShowSidecarWelcome()

	panel := New(store, nil)
	defer panel.Release()
	tt := makePanelTester(t, store, panel, 960, 720)
	tt.Frame()
	tt.Frame()

	// Core essential entries remain visible on fresh curated-v2 install.
	for _, want := range []string{"文件", "消息通道 (微信/钉钉/TG)", "网页哨兵"} {
		if !tt.HasText(want) {
			t.Fatalf("expected core welcome launcher item %q on fresh install; texts=%v", want, tt.Texts())
		}
	}
	// Dev/advanced viewers and opt-in modules stay hidden until enabled.
	for _, hidden := range []string{"Worktree 工作区", "黑板", "终端", "浏览器", "AI 网页台", "识海"} {
		if tt.HasText(hidden) {
			t.Fatalf("expected default-OFF welcome launcher item %q to be hidden on fresh install; texts=%v", hidden, tt.Texts())
		}
	}

	// Enabling git-diff-viewer + xterm-viewer dynamically reveals them!
	store.SetEnabledPlugins(map[string]bool{
		"git-diff-viewer": true,
		"xterm-viewer":    true,
	})
	tt.Frame()
	if !tt.HasText("Worktree 工作区") || !tt.HasText("终端") {
		t.Fatalf("expected Worktree 工作区 and 终端 to appear after enabling their plugins; texts=%v", tt.Texts())
	}
}
