package sidecar

import (
	"context"
	"encoding/json"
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

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func TestFileExplorerToolbarCRUDAndUpload(t *testing.T) {
	var (
		mu             sync.Mutex
		lastHideHidden string
		mkdirCalls     []string
		uploadCalls    []string
		openSysCalls   []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/files/tree":
			mu.Lock()
			lastHideHidden = r.URL.Query().Get("hide_hidden")
			mu.Unlock()
			srcChildren := []api.FileTreeEntry{
				{Name: "main.go", Path: "/ws/demo/src/main.go", Size: 240},
			}
			items := []api.FileTreeEntry{
				{Name: "src", Path: "/ws/demo/src", IsDir: true, Children: &srcChildren},
				{Name: "README.md", Path: "/ws/demo/README.md", Size: 128},
			}
			if r.URL.Query().Get("hide_hidden") != "1" {
				items = append(items, api.FileTreeEntry{Name: ".env", Path: "/ws/demo/.env", Size: 32})
			}
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root:  "/ws/demo",
				Items: items,
			})

		case "/api/v1/git/status":
			_ = json.NewEncoder(w).Encode(api.GitStatus{
				Workspace:     "/ws/demo",
				CurrentBranch: "main",
				ChangedFiles:  1,
				Files: []api.GitFile{
					{Path: "src/main.go", Status: "M"},
				},
			})

		case "/api/v1/files/mkdir":
			var body struct {
				ParentPath string `json:"parent_path"`
				Name       string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			created := strings.TrimRight(body.ParentPath, "/") + "/" + body.Name
			mu.Lock()
			mkdirCalls = append(mkdirCalls, created)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.CreateDirectoryResult{OK: true, Path: created})

		case "/api/v1/files/upload":
			if err := r.ParseMultipartForm(8 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f, hdr, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			raw, _ := io.ReadAll(f)
			_ = f.Close()
			parent := r.FormValue("parent")
			mu.Lock()
			uploadCalls = append(uploadCalls, parent+"|"+hdr.Filename+"|"+string(raw))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.UploadWorkspaceFileResult{
				OK:   true,
				Path: strings.TrimRight(parent, "/") + "/" + hdr.Filename,
				Name: hdr.Filename,
				Size: int64(len(raw)),
			})

		case "/api/v1/system/open-file":
			var body struct {
				Path   string `json:"path"`
				Action string `json:"action"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			openSysCalls = append(openSysCalls, body.Action+":"+body.Path)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.OpenSystemFileResponse{Status: "ok", Opened: body.Path})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	panel.openPathFn = nil // exercise /api/v1/system/open-file for root reveal

	panel.pickUploadFilesFn = func() ([]pickedUploadFile, error) {
		return []pickedUploadFile{
			{Name: "design.txt", Data: []byte("braun et66")},
		}, nil
	}

	tt := makePanelTester(t, store, panel, 980, 720)
	waitUntil(t, tt, store, "initial tree and hidden .env loaded", func() bool {
		return tt.HasText("src") && tt.HasText(".env") && tt.HasText("README.md")
	})

	// 1. Expand All / Collapse All toggle
	if err := tt.Click("展开全部"); err != nil {
		t.Fatalf("click 展开全部: %v", err)
	}
	tt.Frame()
	if !tt.HasText("main.go") {
		t.Fatalf("expected main.go visible after 展开全部; texts=%v", tt.Texts())
	}
	// Git status badge M rendered on modified file src/main.go
	waitUntil(t, tt, store, "git status badge loaded", func() bool {
		return tt.HasText("M")
	})
	if err := tt.Click("折叠全部"); err != nil {
		t.Fatalf("click 折叠全部: %v", err)
	}
	tt.Frame()
	if tt.HasText("main.go") {
		t.Fatalf("expected main.go hidden after 折叠全部; texts=%v", tt.Texts())
	}

	// 2. Toggle Hide Hidden Files -> hides .env and queries hide_hidden=1
	if err := tt.Click("隐藏文件"); err != nil {
		t.Fatalf("click 隐藏文件: %v", err)
	}
	waitUntil(t, tt, store, "hidden files filtered", func() bool {
		mu.Lock()
		hh := lastHideHidden
		mu.Unlock()
		return hh == "1" && !tt.HasText(".env")
	})

	// 3. New Folder modal -> POST /api/v1/files/mkdir
	if err := tt.Click("新建文件夹"); err != nil {
		t.Fatalf("click 新建文件夹: %v", err)
	}
	tt.Frame()
	if !panel.fileModalOpenSig().Peek() || panel.fileModalKind != "new-dir" {
		t.Fatalf("expected new-dir modal open, got open=%v kind=%q", panel.fileModalOpenSig().Peek(), panel.fileModalKind)
	}
	panel.fileModalInputSig().Set("components")
	tt.Frame()
	if err := tt.Click("确认新建文件夹"); err != nil {
		t.Fatalf("click 确认新建文件夹: %v", err)
	}
	waitUntil(t, tt, store, "mkdir API called", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(mkdirCalls) == 1 && mkdirCalls[0] == "/ws/demo/components"
	})

	// 4. Upload File toolbar button -> POST /api/v1/files/upload
	if err := tt.Click("上传文件"); err != nil {
		t.Fatalf("click 上传文件: %v", err)
	}
	waitUntil(t, tt, store, "upload API called via picker", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(uploadCalls) == 1 && uploadCalls[0] == "/ws/demo|design.txt|braun et66"
	})

	// 5. OS Drag-and-Drop file upload onto file tree pane
	tmpDrop := filepath.Join(t.TempDir(), "dropped.md")
	if err := os.WriteFile(tmpDrop, []byte("# Dropped"), 0o644); err != nil {
		t.Fatalf("write drop file: %v", err)
	}
	if rect, ok := tt.Find("README.md"); ok {
		tt.DropFiles(ui.Point{X: rect.X + 10, Y: rect.Y + 10}, tmpDrop)
		waitUntil(t, tt, store, "drag-drop upload API called", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(uploadCalls) >= 2 && strings.Contains(uploadCalls[len(uploadCalls)-1], "dropped.md|# Dropped")
		})
	}

	// 6. Open workspace root in OS file explorer
	if err := tt.Click("在文件管理器中打开根目录"); err != nil {
		t.Fatalf("click 在文件管理器中打开根目录: %v", err)
	}
	waitUntil(t, tt, store, "open-file API called for workspace root", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(openSysCalls) == 1 && openSysCalls[0] == "open:/ws/demo"
	})
}

func TestFileExplorerContextMenuActionsAndModals(t *testing.T) {
	var (
		mu          sync.Mutex
		renamedFrom string
		renamedTo   string
		deletedPath string
		stagedPaths []string
		writtenPath string
		attachedCnt int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/files/tree":
			srcChildren := []api.FileTreeEntry{
				{Name: "main.go", Path: "/ws/demo/src/main.go", Size: 64},
				{Name: "query.sql", Path: "/ws/demo/src/query.sql", Size: 40},
			}
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: "/ws/demo",
				Items: []api.FileTreeEntry{
					{Name: "src", Path: "/ws/demo/src", IsDir: true, Children: &srcChildren},
					{Name: "notes.md", Path: "/ws/demo/notes.md", Size: 20},
				},
			})

		case "/api/v1/files/raw":
			p := r.URL.Query().Get("path")
			if strings.HasSuffix(p, "query.sql") {
				_, _ = w.Write([]byte("SELECT 1 AS ok;"))
				return
			}
			_, _ = w.Write([]byte(sampleGoFile))

		case "/api/v1/files/stage":
			var body struct {
				Paths           []string `json:"paths"`
				CopyToClipboard bool     `json:"copy_to_clipboard"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			stagedPaths = append([]string(nil), body.Paths...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.StageFilesResult{
				OK:           true,
				LocalPaths:   body.Paths,
				ClipboardSet: body.CopyToClipboard,
			})

		case "/api/v1/files/rename":
			var body struct {
				Path string `json:"path"`
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			renamedFrom = body.Path
			renamedTo = "/ws/demo/src/" + body.Name
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.RenameFileResult{
				OK:   true,
				Path: "/ws/demo/src/" + body.Name,
				Name: body.Name,
			})

		case "/api/v1/files/delete":
			var body struct {
				Path string `json:"path"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			deletedPath = body.Path
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.DeleteFileResult{
				OK:   true,
				Path: body.Path,
			})

		case "/api/v1/system/write-file":
			var body struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			writtenPath = body.Path
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "path": body.Path})

		case "/api/v1/attachments":
			mu.Lock()
			attachedCnt++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Attachment{
				ID:        "att-file-1",
				Name:      "main.go",
				MediaType: "text/plain",
				Size:      int64(len(sampleGoFile)),
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)

	var savedName string
	var savedBytes []byte
	panel.saveDownloadFileFn = func(_, suggestedName string, data []byte) (bool, string, error) {
		mu.Lock()
		savedName = suggestedName
		savedBytes = append([]byte(nil), data...)
		mu.Unlock()
		return true, "/tmp/" + suggestedName, nil
	}

	tt := makePanelTester(t, store, panel, 980, 740)
	waitUntil(t, tt, store, "tree loaded", func() bool {
		return tt.HasText("src") && tt.HasText("notes.md")
	})

	// Expand src folder
	if err := tt.Click("src"); err != nil {
		t.Fatalf("click src: %v", err)
	}
	tt.Frame()

	// 1. Right-click main.go -> 引用到对话
	if err := tt.RightClick("main.go"); err != nil {
		t.Fatalf("right click main.go: %v", err)
	}
	if err := tt.ChooseMenuItem("引用到对话"); err != nil {
		t.Fatalf("choose 引用到对话: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()
	var compInput string
	store.Read(func(st *state.State) { compInput = st.Composer.Input })
	if !strings.Contains(compInput, "@src/main.go") {
		t.Fatalf("expected @src/main.go in Composer.Input, got %q", compInput)
	}

	// 2. Right-click main.go -> 复制相对路径 & 复制文件名
	if err := tt.RightClick("main.go"); err != nil {
		t.Fatalf("right click main.go for relpath: %v", err)
	}
	if err := tt.ChooseMenuItem("复制相对路径"); err != nil {
		t.Fatalf("choose 复制相对路径: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "src/main.go" {
		t.Fatalf("clipboard = %q, want src/main.go", got)
	}

	if err := tt.RightClick("main.go"); err != nil {
		t.Fatalf("right click main.go for filename: %v", err)
	}
	if err := tt.ChooseMenuItem("复制文件名"); err != nil {
		t.Fatalf("choose 复制文件名: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "main.go" {
		t.Fatalf("clipboard = %q, want main.go", got)
	}

	// 3. Right-click main.go -> 复制文件 (剪贴板) -> POST /api/v1/files/stage
	if err := tt.RightClick("main.go"); err != nil {
		t.Fatalf("right click main.go for stage: %v", err)
	}
	if err := tt.ChooseMenuItem("复制文件 (剪贴板)"); err != nil {
		t.Fatalf("choose 复制文件: %v", err)
	}
	waitUntil(t, tt, store, "stage API called", func() bool {
		mu.Lock()
		ok := len(stagedPaths) == 1 && stagedPaths[0] == "/ws/demo/src/main.go"
		mu.Unlock()
		if !ok {
			return false
		}
		panel.mu.Lock()
		busy := panel.fileMutating
		panel.mu.Unlock()
		return !busy
	})

	// 4. Right-click main.go -> 下载 / 另存为
	if err := tt.RightClick("main.go"); err != nil {
		t.Fatalf("right click main.go for download: %v", err)
	}
	if err := tt.ChooseMenuItem("下载 / 另存为"); err != nil {
		t.Fatalf("choose 下载 / 另存为: %v", err)
	}
	waitUntil(t, tt, store, "download saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return savedName == "main.go" && strings.Contains(string(savedBytes), "hello astrorder")
	})

	// 5. Right-click main.go -> 作为附件添加到对话
	if err := tt.RightClick("main.go"); err != nil {
		t.Fatalf("right click main.go for attach: %v", err)
	}
	if err := tt.ChooseMenuItem("作为附件添加到对话"); err != nil {
		t.Fatalf("choose 作为附件添加到对话: %v", err)
	}
	waitUntil(t, tt, store, "attachment added to Composer", func() bool {
		var n int
		store.Read(func(st *state.State) { n = len(st.Composer.Attachments) })
		return n == 1
	})

	// 6. Right-click main.go -> 重命名 modal
	if err := tt.RightClick("main.go"); err != nil {
		t.Fatalf("right click main.go for rename: %v", err)
	}
	if err := tt.ChooseMenuItem("重命名"); err != nil {
		t.Fatalf("choose 重命名: %v", err)
	}
	tt.Frame()
	if !panel.fileModalOpenSig().Peek() || panel.fileModalKind != "rename" || panel.fileModalInputSig().Peek() != "main.go" {
		t.Fatalf("expected rename modal prefilled with main.go, got open=%v kind=%q input=%q",
			panel.fileModalOpenSig().Peek(), panel.fileModalKind, panel.fileModalInputSig().Peek())
	}
	panel.fileModalInputSig().Set("app.go")
	tt.Frame()
	if err := tt.Click("确认重命名"); err != nil {
		t.Fatalf("click 确认重命名: %v", err)
	}
	waitUntil(t, tt, store, "rename API called", func() bool {
		mu.Lock()
		done := renamedFrom == "/ws/demo/src/main.go" && renamedTo == "/ws/demo/src/app.go"
		mu.Unlock()
		if !done {
			return false
		}
		var loading bool
		store.Read(func(st *state.State) { loading = st.Sidecar.Loading })
		return !loading
	})

	// 7. Right-click notes.md -> 删除 confirmation modal
	if err := tt.RightClick("notes.md"); err != nil {
		t.Fatalf("right click notes.md for delete: %v", err)
	}
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatalf("choose 删除: %v", err)
	}
	tt.Frame()
	if !panel.fileModalOpenSig().Peek() || panel.fileModalKind != "delete" {
		t.Fatalf("expected delete modal open, got open=%v kind=%q", panel.fileModalOpenSig().Peek(), panel.fileModalKind)
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	waitUntil(t, tt, store, "delete API called", func() bool {
		mu.Lock()
		done := deletedPath == "/ws/demo/notes.md"
		mu.Unlock()
		if !done {
			return false
		}
		var loading bool
		store.Read(func(st *state.State) { loading = st.Sidecar.Loading })
		return !loading
	})

	// 8. Right-click SQL file -> 在 DBX 数据库中打开 (requires dbx-viewer enabled)
	store.SetPluginEnabled("dbx-viewer", true)
	tt.Frame()
	if err := tt.RightClick("query.sql"); err != nil {
		t.Fatalf("right click query.sql: %v", err)
	}
	if err := tt.ChooseMenuItem("在 DBX 数据库中打开"); err != nil {
		t.Fatalf("choose 在 DBX 数据库中打开: %v (menu=%v)", err, tt.Menu())
	}
	waitUntil(t, tt, store, "SQL opened in DBX tab", func() bool {
		var tab state.SidecarTab
		store.Read(func(st *state.State) { tab = st.Sidecar.Tab })
		return tab == SidecarDBX
	})

	// 9. Return to Files tab, right-click folder "src" -> 在此新建文件 modal
	panel.OpenTab(state.SidecarFiles)
	tt.Frame()
	if err := tt.RightClick("src"); err != nil {
		t.Fatalf("right click src folder: %v", err)
	}
	if err := tt.ChooseMenuItem("在此新建文件"); err != nil {
		t.Fatalf("choose 在此新建文件: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()
	panel.fileModalInputSig().Set("helper.go")
	tt.Frame()
	if err := tt.Click("确认新建文件"); err != nil {
		t.Fatalf("click 确认新建文件: %v", err)
	}
	waitUntil(t, tt, store, "new file created inside src", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return writtenPath == "/ws/demo/src/helper.go"
	})
}

func TestFileExplorerContentSearchAndLineJump(t *testing.T) {
	wsDir := t.TempDir()
	svcPath := filepath.Join(wsDir, "service.go")
	srcText := "package svc\n\nfunc Run() string {\n\treturn \"FindMeToken_42\"\n}\n"
	if err := os.WriteFile(svcPath, []byte(srcText), 0o644); err != nil {
		t.Fatalf("write service.go: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/tree":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: wsDir,
				Items: []api.FileTreeEntry{
					{Name: "service.go", Path: svcPath, Size: int64(len(srcText))},
				},
			})
		case "/api/v1/files/raw":
			_, _ = w.Write([]byte(srcText))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := state.NewStore()
	store.ApplyBootstrap(api.BootstrapPayload{
		Sessions: []api.Session{
			{ID: "s-cs", AgentID: "a-1", Title: "Content Search", Workspace: wsDir},
		},
	})
	store.SetActiveSession("a-1", "s-cs")
	store.OpenSidecar(state.SidecarFiles)

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	tt := makePanelTester(t, store, panel, 980, 720)
	waitUntil(t, tt, store, "tree loaded", func() bool {
		return tt.HasText("service.go")
	})

	// Switch to 内容 search mode and search for FindMeToken_42
	if err := tt.Click("内容"); err != nil {
		t.Fatalf("click 内容 search mode: %v", err)
	}
	panel.fileQuerySig().Set("FindMeToken_42")
	waitUntil(t, tt, store, "content search result shown", func() bool {
		return tt.HasText("L4") && tt.HasText("找到 1 处内容匹配")
	})

	// Click result card -> opens service.go and jumps directly to line 4 (0-based line 3)!
	if err := tt.Click("service.go:4"); err != nil {
		t.Fatalf("click content search match: %v", err)
	}
	waitUntil(t, tt, store, "jumped to line 4 in service.go", func() bool {
		doc := panel.fileDocs[svcPath]
		return doc != nil && doc.editorState != nil && doc.editorState.CursorPos().Line == 3
	})
}

func TestCodeAndMarkdownViewerParityFeatures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/raw":
			p := r.URL.Query().Get("path")
			switch {
			case strings.HasSuffix(p, "README.md"):
				_, _ = w.Write([]byte("# Architecture\n\n## Intro\nHello markdown search target.\n\n## Details\nMore details here.\n"))
			case strings.HasSuffix(p, "flow.mmd"):
				_, _ = w.Write([]byte("flowchart LR\n  A --> B\n"))
			default:
				_, _ = w.Write([]byte("package main\n\nfunc greet() {\n\tprintln(\"alpha\")\n\tprintln(\"Alpha\")\n}\n"))
			}
		case "/api/v1/system/write-file":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	store.SetSidecarWidth(760)
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)

	const goPath = "/ws/demo/src/greet.go"
	panel.OpenFile(goPath)

	tt := makePanelTester(t, store, panel, 1180, 760)
	waitUntil(t, tt, store, "greet.go loaded", func() bool {
		return strings.Contains(panel.CodeContent(), "alpha")
	})

	// 1. Toggle in-file Find bar via toolbar 查找 button (also works with Ctrl+F)
	if err := tt.Click("查找"); err != nil {
		t.Fatalf("click 查找: %v", err)
	}
	tt.Frame()
	doc := panel.fileDocs[goPath]
	if doc == nil || !doc.findOpen.Peek() {
		t.Fatal("expected find bar open after clicking 查找")
	}

	// Case-insensitive search matches both "alpha" and "Alpha" (2 matches)
	doc.findQuery.Set("alpha")
	tt.Frame()
	if !tt.HasText("1/2") {
		t.Fatalf("expected 1/2 matches for 'alpha', got texts=%v", tt.Texts())
	}
	if err := tt.Click("下一处"); err != nil {
		t.Fatalf("click 下一处: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2/2") {
		t.Fatalf("expected 2/2 after clicking 下一处, got texts=%v", tt.Texts())
	}

	// Toggle case-sensitive Aa -> only 1 match ("alpha")
	if err := tt.Click("Aa"); err != nil {
		t.Fatalf("click Aa: %v", err)
	}
	tt.Frame()
	if !tt.HasText("1/1") {
		t.Fatalf("expected 1/1 case-sensitive match, got texts=%v", tt.Texts())
	}

	// Expand replace bar and replace all -> replaces "alpha" with "beta"
	if err := tt.Click("展开替换"); err != nil {
		t.Fatalf("click 展开替换: %v", err)
	}
	tt.Frame()
	doc.findReplaceText.Set("beta")
	tt.Frame()
	if err := tt.Click("全部替换"); err != nil {
		t.Fatalf("click 全部替换: %v", err)
	}
	tt.Frame()
	if !strings.Contains(panel.CodeContent(), `"beta"`) || !strings.Contains(panel.CodeContent(), `"Alpha"`) {
		t.Fatalf("unexpected content after case-sensitive replace all: %q", panel.CodeContent())
	}
	if !panel.IsCodeDirty() {
		t.Fatal("expected editor dirty after replace all")
	}

	// Close find bar, then re-open via Ctrl+F shortcut and test Go-to-Line via Ctrl+G!
	if err := tt.Click("关闭查找"); err != nil {
		t.Fatalf("click 关闭查找: %v", err)
	}
	tt.Frame()
	if doc.findOpen.Peek() {
		t.Fatal("expected find bar closed after 关闭查找")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !doc.findOpen.Peek() {
		t.Fatal("expected find bar reopened via Cmd/Ctrl+F shortcut")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if doc.findOpen.Peek() {
		t.Fatal("expected find bar closed via Escape key")
	}
	tt.Key(ui.Cmd, ui.KeyG)
	tt.Frame()
	if !doc.gotoLineOpen.Peek() {
		t.Fatal("expected goto-line bar opened via Cmd/Ctrl+G shortcut")
	}
	doc.gotoLineInput.Set("5")
	tt.Frame()
	if err := tt.Click("跳转"); err != nil {
		t.Fatalf("click 跳转: %v", err)
	}
	tt.Frame()
	if doc.editorState.CursorPos().Line != 4 {
		t.Fatalf("expected cursor jumped to line 5 (0-based 4), got %d", doc.editorState.CursorPos().Line)
	}

	// 2. Toggle line numbers, soft wrap, font size
	if err := tt.Click("切换行号"); err != nil {
		t.Fatalf("click 切换行号: %v", err)
	}
	tt.Frame()
	if doc.editorState.LineNumbers != editor.LineNumbersOff {
		t.Fatalf("expected LineNumbersOff after clicking 切换行号, got %v", doc.editorState.LineNumbers)
	}
	if err := tt.Click("换行"); err != nil {
		t.Fatalf("click 换行: %v", err)
	}
	tt.Frame()
	if !panel.codeWrap || !doc.editorState.SoftWrap {
		t.Fatal("expected SoftWrap enabled after clicking 换行")
	}
	origFont := panel.effectiveCodeFontSize()
	if err := tt.Click("放大字体"); err != nil {
		t.Fatalf("click 放大字体: %v", err)
	}
	tt.Frame()
	if panel.effectiveCodeFontSize() <= origFont {
		t.Fatalf("expected font size increased from %.1f, got %.1f", origFont, panel.effectiveCodeFontSize())
	}

	// 3. Language selector dropdown
	if err := tt.Click("语言: Go"); err != nil {
		t.Fatalf("click 语言: Go: %v", err)
	}
	if err := tt.ChooseMenuItem("Plain Text (纯文本)"); err != nil {
		t.Fatalf("choose Plain Text: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()
	if doc.editorState.Buffer.Language() != nil {
		t.Fatalf("expected nil language after selecting Plain Text, got %v", doc.editorState.Buffer.Language())
	}

	// 4. Quote selection to Chat Composer
	selIdx := strings.Index(panel.CodeContent(), `println("beta")`)
	if selIdx < 0 {
		t.Fatal("expected println(\"beta\") in buffer")
	}
	doc.editorState.Select(selIdx, selIdx+len(`println("beta")`))
	tt.Frame()
	if err := tt.Click("引用到对话"); err != nil {
		t.Fatalf("click 引用到对话: %v", err)
	}
	tt.Frame()
	var compText string
	store.Read(func(st *state.State) { compText = st.Composer.Input })
	if !strings.Contains(compText, "src/greet.go#L4") || !strings.Contains(compText, `println("beta")`) {
		t.Fatalf("expected quoted code snippet with line anchor, got %q", compText)
	}

	// 5. Copy Full Content via 更多文件操作 menu
	if err := tt.Click("更多文件操作"); err != nil {
		t.Fatalf("click 更多文件操作: %v", err)
	}
	if err := tt.ChooseMenuItem("复制全文"); err != nil {
		t.Fatalf("choose 复制全文: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()
	if !strings.Contains(tt.Clipboard(), `println("beta")`) {
		t.Fatalf("expected full file content in clipboard, got %q", tt.Clipboard())
	}

	// 6. Markdown 3-mode switcher (阅读 | 分栏 | 源码) + Find in Reading Mode -> 定位源码
	const mdPath = "/ws/demo/README.md"
	panel.OpenFile(mdPath)
	waitUntil(t, tt, store, "README.md loaded", func() bool {
		return tt.HasText("阅读") && tt.HasText("分栏") && tt.HasText("源码") && tt.HasText("目录")
	})
	if err := tt.Click("查找"); err != nil {
		t.Fatalf("click 查找 in markdown reading mode: %v", err)
	}
	tt.Frame()
	mdDoc := panel.fileDocs[mdPath]
	mdDoc.findQuery.Set("target")
	tt.Frame()
	if !tt.HasText("1/1") || !tt.HasText("定位源码") {
		t.Fatalf("expected 1/1 match & 定位源码 in markdown reading find bar; texts=%v", tt.Texts())
	}
	if err := tt.Click("定位源码"); err != nil {
		t.Fatalf("click 定位源码: %v", err)
	}
	tt.Frame()
	if mdDoc.mdMode.Peek() != "source" {
		t.Fatalf("expected mdMode=source after 定位源码, got %q", mdDoc.mdMode.Peek())
	}

	// Switch to 分栏 (Split live editor + preview) and verify clean rendering in Light & Dark
	if err := tt.Click("分栏"); err != nil {
		t.Fatalf("click 分栏: %v", err)
	}
	tt.Frame()
	if mdDoc.mdMode.Peek() != "split" {
		t.Fatalf("expected mdMode=split, got %q", mdDoc.mdMode.Peek())
	}
	for _, dark := range []bool{false, true} {
		store.SetDark(dark)
		tt.SetDark(dark)
		tt.Frame()
		if img := tt.Image(); img == nil || img.Bounds().Empty() {
			t.Fatalf("empty image in Markdown split mode (dark=%v)", dark)
		}
	}

	// 7. Mermaid .mmd file offers 1-click 图表预览 targeting standalone /sidecar-preview (never main shell!)
	panel.OpenFile("/ws/demo/flow.mmd")
	waitUntil(t, tt, store, "flow.mmd loaded", func() bool {
		return tt.HasText("图表预览")
	})
	if err := tt.Click("图表预览"); err != nil {
		t.Fatalf("click 图表预览: %v", err)
	}
	tt.Frame()
	spec, ok := panel.PreviewSpec()
	if !ok || !strings.HasPrefix(spec.TargetURL, "/sidecar-preview?") || !strings.Contains(spec.TargetURL, "kind=mermaid") {
		t.Fatalf("expected standalone /sidecar-preview mermaid URL, got ok=%v spec=%+v", ok, spec)
	}
	if !isSafeStandalonePreviewURL(spec.TargetURL) || isSafeStandalonePreviewURL("/") || isSafeStandalonePreviewURL("") {
		t.Fatalf("isSafeStandalonePreviewURL contract mismatch for %q", spec.TargetURL)
	}
}

func TestSidecarTabStripContextMenuAndRecentFiles(t *testing.T) {
	store := newSeededStore()
	panel := New(store, nil)
	panel.OpenFile("/ws/demo/a.go")
	panel.OpenFile("/ws/demo/b.go")
	panel.OpenFile("/ws/demo/c.go")

	tt := makePanelTester(t, store, panel, 1080, 720)
	tt.Frame()

	// Right-click b.go tab -> 关闭右侧标签页 closes c.go and records it in recentClosedFiles
	if err := tt.RightClick("b.go"); err != nil {
		t.Fatalf("right click b.go tab: %v", err)
	}
	if err := tt.ChooseMenuItem("关闭右侧标签页"); err != nil {
		t.Fatalf("choose 关闭右侧标签页: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()

	var tabs []state.SidecarTab
	store.Read(func(st *state.State) { tabs = append([]state.SidecarTab(nil), st.Sidecar.OpenTabs...) })
	if containsSidecarTab(tabs, SidecarFileTab("/ws/demo/c.go")) {
		t.Fatalf("expected c.go closed, got tabs=%v", tabs)
	}
	if len(panel.recentClosedFiles) == 0 || panel.recentClosedFiles[0] != "/ws/demo/c.go" {
		t.Fatalf("expected c.go recorded in recentClosedFiles, got %v", panel.recentClosedFiles)
	}

	// Right-click b.go tab -> 关闭其他标签页 keeps only b.go
	if err := tt.RightClick("b.go"); err != nil {
		t.Fatalf("right click b.go tab for close others: %v", err)
	}
	if err := tt.ChooseMenuItem("关闭其他标签页"); err != nil {
		t.Fatalf("choose 关闭其他标签页: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()
	store.Read(func(st *state.State) { tabs = append([]state.SidecarTab(nil), st.Sidecar.OpenTabs...) })
	if len(tabs) != 1 || tabs[0] != SidecarFileTab("/ws/demo/b.go") {
		t.Fatalf("expected only b.go open, got %v", tabs)
	}

	// Reopen recently closed c.go via 标签页列表 -> 最近关闭的文件
	if err := tt.Click("标签页列表"); err != nil {
		t.Fatalf("click 标签页列表: %v", err)
	}
	if err := tt.ChooseMenuItem("最近关闭的文件", "c.go"); err != nil {
		t.Fatalf("reopen c.go from recent files: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()
	var activeTab state.SidecarTab
	store.Read(func(st *state.State) { activeTab = st.Sidecar.Tab })
	if activeTab != SidecarFileTab("/ws/demo/c.go") {
		t.Fatalf("expected c.go reopened as active tab, got %q", activeTab)
	}
}

func TestImageViewerRotateDownloadAndQuoteParity(t *testing.T) {
	demoPNG := makeSidecarDemoPNG(t, 320, 200)
	var rawHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/raw":
			rawHits.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(demoPNG)
		case "/api/v1/files/tree":
			w.Header().Set("Content-Type", "application/json")
			sub := []api.FileTreeEntry{
				{Name: "shot.png", Path: "/ws/demo/snapshots/shot.png", Size: int64(len(demoPNG))},
			}
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: "/ws/demo",
				Items: []api.FileTreeEntry{
					{Name: "snapshots", Path: "/ws/demo/snapshots", IsDir: true, Children: &sub},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	store.SetSidecarWidth(720)
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)

	var dlMu sync.Mutex
	var dlName string
	var dlLen int
	panel.saveDownloadFileFn = func(_, suggestedName string, data []byte) (bool, string, error) {
		dlMu.Lock()
		dlName = suggestedName
		dlLen = len(data)
		dlMu.Unlock()
		return true, "/tmp/" + suggestedName, nil
	}

	const imgPath = "/ws/demo/snapshots/shot.png"
	panel.OpenFile(imgPath)
	tt := makePanelTester(t, store, panel, 1280, 820)
	waitUntil(t, tt, store, "shot.png decoded", func() bool {
		return tt.HasText("320×200")
	})

	// 1. Rotate 90° CW -> asynchronously swaps bitmap dimensions & displays 旋转 90° in footer
	if err := tt.Click("向右旋转"); err != nil {
		t.Fatalf("click 向右旋转: %v", err)
	}
	tt.Frame()
	if panel.imageRotMap[imgPath] != 90 || !tt.HasText("旋转 90°") {
		t.Fatalf("expected 90 deg rotation, got deg=%d texts=%v", panel.imageRotMap[imgPath], tt.Texts())
	}
	waitUntil(t, tt, store, "async 90 deg rotated bitmap ready", func() bool {
		panel.mu.Lock()
		defer panel.mu.Unlock()
		entry := panel.imageCache[imgPath]
		return entry != nil && entry.rotatedDims[90] == [2]int{200, 320} && entry.rotatedBmps[90] != nil
	})

	// Rotate 90° CCW -> back to 0°
	if err := tt.Click("向左旋转"); err != nil {
		t.Fatalf("click 向左旋转: %v", err)
	}
	tt.Frame()
	if panel.imageRotMap[imgPath] != 0 || tt.HasText("旋转 90°") {
		t.Fatalf("expected rotation reset to 0, got deg=%d", panel.imageRotMap[imgPath])
	}

	// 2. Download image -> calls saveDownloadFileFn with raw bytes
	if err := tt.Click("下载图片"); err != nil {
		t.Fatalf("click 下载图片: %v", err)
	}
	waitUntil(t, tt, store, "image saved via dialog hook", func() bool {
		dlMu.Lock()
		defer dlMu.Unlock()
		return dlName == "shot.png" && dlLen == len(demoPNG)
	})

	// 3. Quote image path to Composer
	if err := tt.Click("引用到对话"); err != nil {
		t.Fatalf("click 引用到对话: %v", err)
	}
	tt.Frame()
	var comp string
	store.Read(func(st *state.State) { comp = st.Composer.Input })
	if !strings.Contains(comp, "@snapshots/shot.png") {
		t.Fatalf("expected @snapshots/shot.png in Composer.Input, got %q", comp)
	}

	// 4. Locate in File Tree automatically expands parent folder "snapshots"!
	if err := tt.Click("在文件树中定位"); err != nil {
		t.Fatalf("click 在文件树中定位: %v", err)
	}
	tt.Frame()
	if !panel.expandedDirs["/ws/demo/snapshots"] {
		t.Fatalf("expected ancestor folder /ws/demo/snapshots expanded, got %+v", panel.expandedDirs)
	}

	// Ensure unused helper check stays clean.
	_ = context.Background()
}

func TestFileTreeHoverMoreMenuStaysOpenAfterPointerLeavesRow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/files/tree" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: "/ws/demo",
				Items: []api.FileTreeEntry{
					{Name: "notes.md", Path: "/ws/demo/notes.md", Size: 128},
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
	tt := makePanelTester(t, store, panel, 980, 740)
	waitUntil(t, tt, store, "tree loaded", func() bool {
		return tt.HasText("notes.md")
	})

	rowRect, ok := tt.Find("notes.md")
	if !ok {
		t.Fatalf("notes.md row not found; texts=%v", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: rowRect.X + rowRect.W/2, Y: rowRect.Y + rowRect.H/2})
	tt.Frame()

	if err := tt.Click("操作·notes.md"); err != nil {
		t.Fatalf("click hover ··· button: %v", err)
	}
	if len(tt.Menu()) == 0 {
		t.Fatalf("expected file tree popover menu to open after clicking ···")
	}

	// Move pointer completely off the file tree row and pump frames.
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if len(tt.Menu()) == 0 {
		t.Fatalf("file tree ··· menu vanished prematurely after pointer left row")
	}
	if err := tt.ChooseMenuItem("复制相对路径"); err != nil {
		t.Fatalf("choose 复制相对路径: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()

	if got := tt.Clipboard(); got != "notes.md" {
		t.Fatalf("clipboard = %q, want notes.md", got)
	}
	if panel.openFileTreeMenuPath != "" {
		t.Fatalf("expected openFileTreeMenuPath cleared after close, got %q", panel.openFileTreeMenuPath)
	}
}
