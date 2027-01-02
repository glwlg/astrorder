package sidecar

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type flatTreeRow struct {
	entry api.FileTreeEntry
	depth int
}

type mdHeadingItem struct {
	Level int
	Title string
	Line  int
}

type savedDocResult struct {
	content string
	mtimeMs int64
	sha256  string
}

type openFileDoc struct {
	path              string
	origContent       string
	origMtimeMs       int64
	origSHA256        string
	lastStoreContent  string
	binary            bool
	editorState       *editor.State
	mdMode            *ui.Signal[string] // "preview" (default for .md) | "split" | "source"
	tocOpen           *ui.Signal[bool]
	activeHeadingIdx  *ui.Signal[int]
	previewScroll     *ui.ScrollState
	mdView            *markdown.ViewElement
	forceReload       bool
	appliedLineSeq    uint64
	langOverride      string
	findOpen          *ui.Signal[bool]
	findReplaceOpen   *ui.Signal[bool]
	findQuery         *ui.Signal[string]
	findReplaceText   *ui.Signal[string]
	findCaseSensitive *ui.Signal[bool]
	findRev           *ui.Signal[uint64]
	findMatchIdx      int
	findLastQuery     string
	findLastCase      bool
	findLastVersion   uint64
	findMatches       []textMatchRange
	gotoLineOpen      *ui.Signal[bool]
	gotoLineInput     *ui.Signal[string]
}

func newOpenFileDoc(filePath, defaultMode string) *openFileDoc {
	if defaultMode == "" {
		defaultMode = "source"
	}
	return &openFileDoc{
		path:              filePath,
		mdMode:            ui.NewSignal(defaultMode).OwnedWrite(),
		tocOpen:           ui.NewSignal(true).OwnedWrite(),
		activeHeadingIdx:  ui.NewSignal(0).OwnedWrite(),
		previewScroll:     ui.NewScrollState(),
		findOpen:          ui.NewSignal(false).OwnedWrite(),
		findReplaceOpen:   ui.NewSignal(false).OwnedWrite(),
		findQuery:         ui.NewSignal("").OwnedWrite(),
		findReplaceText:   ui.NewSignal("").OwnedWrite(),
		findCaseSensitive: ui.NewSignal(false).OwnedWrite(),
		findRev:           ui.NewSignal(uint64(0)).OwnedWrite(),
		gotoLineOpen:      ui.NewSignal(false).OwnedWrite(),
		gotoLineInput:     ui.NewSignal("").OwnedWrite(),
	}
}

func (d *openFileDoc) ensureSignals() {
	if d == nil {
		return
	}
	if d.mdMode == nil {
		d.mdMode = ui.NewSignal("source").OwnedWrite()
	}
	if d.tocOpen == nil {
		d.tocOpen = ui.NewSignal(true).OwnedWrite()
	}
	if d.activeHeadingIdx == nil {
		d.activeHeadingIdx = ui.NewSignal(0).OwnedWrite()
	}
	if d.previewScroll == nil {
		d.previewScroll = ui.NewScrollState()
	}
	if d.findOpen == nil {
		d.findOpen = ui.NewSignal(false).OwnedWrite()
	}
	if d.findReplaceOpen == nil {
		d.findReplaceOpen = ui.NewSignal(false).OwnedWrite()
	}
	if d.findQuery == nil {
		d.findQuery = ui.NewSignal("").OwnedWrite()
	}
	if d.findReplaceText == nil {
		d.findReplaceText = ui.NewSignal("").OwnedWrite()
	}
	if d.findCaseSensitive == nil {
		d.findCaseSensitive = ui.NewSignal(false).OwnedWrite()
	}
	if d.findRev == nil {
		d.findRev = ui.NewSignal(uint64(0)).OwnedWrite()
	}
	if d.gotoLineOpen == nil {
		d.gotoLineOpen = ui.NewSignal(false).OwnedWrite()
	}
	if d.gotoLineInput == nil {
		d.gotoLineInput = ui.NewSignal("").OwnedWrite()
	}
}

func (d *openFileDoc) bumpFindRev() {
	if d == nil {
		return
	}
	d.ensureSignals()
	d.findRev.Set(d.findRev.Peek() + 1)
}

func (d *openFileDoc) isDirty() bool {
	if d == nil || d.binary || d.editorState == nil || d.editorState.Buffer == nil {
		return false
	}
	// O(1) zero-allocation dirty check using editor.Buffer's native saved-snapshot marker.
	return d.editorState.Buffer.Modified()
}

func (p *Panel) ensureFileDoc(filePath string) *openFileDoc {
	if p.fileDocs == nil {
		p.fileDocs = make(map[string]*openFileDoc)
	}
	doc := p.fileDocs[filePath]
	if doc == nil {
		defaultMode := "source"
		if isMarkdownFile(filePath) {
			defaultMode = "preview"
		}
		doc = newOpenFileDoc(filePath, defaultMode)
		p.fileDocs[filePath] = doc
	}
	doc.ensureSignals()
	return doc
}

func (p *Panel) activeFileDoc() *openFileDoc {
	if p == nil {
		return nil
	}
	if p.store != nil {
		var curTab state.SidecarTab
		p.store.Read(func(st *state.State) { curTab = st.Sidecar.Tab })
		if fp, ok := SidecarFilePath(curTab); ok {
			if doc := p.fileDocs[fp]; doc != nil {
				return doc
			}
		}
	}
	if p.codePath != "" {
		if doc := p.fileDocs[p.codePath]; doc != nil {
			return doc
		}
	}
	return nil
}

func (p *Panel) dropOpenFileDoc(filePath string) {
	if p == nil {
		return
	}
	delete(p.fileDocs, filePath)
	delete(p.imageZoomMap, filePath)
	delete(p.imageFitMap, filePath)
	delete(p.imageRotMap, filePath)
	p.mu.Lock()
	delete(p.fileRequested, filePath)
	delete(p.imageCache, filePath)
	delete(p.imageLoadingMap, filePath)
	delete(p.imageRequested, filePath)
	p.mu.Unlock()
	if p.codePath == filePath {
		p.codePath = ""
		p.codeState = nil
		p.codeOrigContent = ""
		p.codeLastStoreContent = ""
		p.codeBinary = false
	}
}

func (p *Panel) cachedFileContent(filePath string) (string, bool) {
	if p == nil {
		return "", false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.fileContentCache[filePath]
	return c, ok
}

// IsCodeDirty reports whether the currently open file in the Sidecar editor has
// unsaved modifications relative to its loaded/saved baseline.
func (p *Panel) IsCodeDirty() bool {
	if doc := p.activeFileDoc(); doc != nil {
		return doc.isDirty()
	}
	if p == nil || p.codeBinary || p.codeState == nil || p.codeState.Buffer == nil {
		return false
	}
	return p.codeState.Buffer.Modified()
}

// CodeContent returns the current text inside the editable Sidecar file editor.
func (p *Panel) CodeContent() string {
	if doc := p.activeFileDoc(); doc != nil && !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil {
		return bufferContent(doc.editorState.Buffer)
	}
	if p == nil || p.codeBinary || p.codeState == nil || p.codeState.Buffer == nil {
		return ""
	}
	return bufferContent(p.codeState.Buffer)
}

// SetEditorContent updates the live editable buffer without changing the saved baseline,
// marking the editor dirty when text differs from the loaded/saved original content.
func (p *Panel) SetEditorContent(text string) {
	if doc := p.activeFileDoc(); doc != nil && !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil {
		doc.editorState.Buffer.Set(text)
		if text == doc.origContent {
			doc.editorState.Buffer.MarkSaved()
		}
		return
	}
	if p == nil || p.codeBinary || p.codeState == nil || p.codeState.Buffer == nil {
		return
	}
	p.codeState.Buffer.Set(text)
	if text == p.codeOrigContent {
		p.codeState.Buffer.MarkSaved()
	}
}

func extractMarkdownHeadings(src string) []mdHeadingItem {
	var out []mdHeadingItem
	inFence := false
	lines := strings.Split(src, "\n")
	for idx, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(trimmed, "#") {
			continue
		}
		lvl := 0
		for lvl < len(trimmed) && lvl < 6 && trimmed[lvl] == '#' {
			lvl++
		}
		if lvl == 0 || lvl >= len(trimmed) || (trimmed[lvl] != ' ' && trimmed[lvl] != '\t') {
			continue
		}
		title := strings.TrimSpace(trimmed[lvl:])
		title = strings.TrimRight(title, "# ")
		if title == "" {
			continue
		}
		out = append(out, mdHeadingItem{
			Level: lvl,
			Title: title,
			Line:  idx + 1,
		})
	}
	return out
}

func bufferContent(buf *editor.Buffer) string {
	if buf == nil {
		return ""
	}
	var b bytes.Buffer
	_, _ = buf.WriteTo(&b)
	return b.String()
}

func isMarkdownFile(filePath string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filePath)))
	return ext == ".md" || ext == ".mdx" || ext == ".markdown"
}

func isSQLFile(filePath string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filePath)))
	switch ext {
	case ".sql", ".ddl", ".psql", ".plpgsql", ".plsql", ".tsql":
		return true
	default:
		return false
	}
}

func isReadingModeStr(mode string) bool {
	return mode == "preview" || mode == ""
}

type fileSearchWatchKey struct {
	mode  string
	query string
}

func (p *Panel) renderFilesTab(c *ui.Context) {
	// 1. Workspace Breadcrumb & Action Toolbar (reactive).
	ui.Dynamic(func() {
		_ = p.store.SidecarSig().Get()
		_ = p.store.ActiveSessionSig().Get()
		dark := p.store.DarkSig().Get()
		_ = p.newFileOpenSig().Get()
		p.localRev().Track()
		p.renderFileExplorerHeader(theme.For(dark), p.snapshot())
	})

	// 2. Persistent Search Bar + Filename/Content Mode Toggle (TextInputBase stays mounted while typing).
	p.renderFileSearchBar()

	// 3. Optional inline New File bar (mounted when newFileOpen is true, persistent while typing).
	ui.Show(p.newFileOpenSig().Get, func() {
		p.renderNewFileBar()
	})

	// Trigger remote filename search or workspace content search when query or mode changes.
	ui.Watch(func() fileSearchWatchKey {
		p.localRev().Track()
		return fileSearchWatchKey{
			mode:  p.effectiveFileSearchMode(),
			query: p.fileQuerySig().Get(),
		}
	}, func(cur, _ fileSearchWatchKey) {
		queryKey := cur.mode + "\x00" + cur.query
		if queryKey == p.lastFileQuery {
			return
		}
		p.lastFileQuery = queryKey
		trimmed := strings.TrimSpace(cur.query)
		if trimmed == "" {
			p.mu.Lock()
			hadState := p.searchActive || len(p.searchResults) > 0 || p.searchLoading ||
				p.contentSearchLoading || len(p.contentSearchResults) > 0
			p.searchActive = false
			p.searchResults = nil
			p.searchQuerySent = ""
			p.searchLoading = false
			p.contentSearchLoading = false
			p.contentSearchQuery = ""
			p.contentSearchResults = nil
			p.mu.Unlock()
			if hadState {
				p.localRev().Bump()
			}
			return
		}
		snap := p.snapshot()
		if cur.mode == "content" {
			p.runContentSearch(snap, trimmed)
		} else if p.canFetch() {
			p.fetchSearchFiles(snap, trimmed)
		}
	})

	// Ctrl+C copies currently selected tree file to system clipboard (1:1 FileTreeViewer.tsx).
	ui.Shortcut(ui.Cmd, ui.KeyC, func() {
		if p.selectedTreePath != "" {
			snap := p.snapshot()
			p.stageCopyFilesToClipboard(snap, []string{resolveFullPath(snap.workspace, p.selectedTreePath)}, c)
		}
	})

	// File tree occupies 100% height inside the File Tree tab and supports OS drag-and-drop file upload.
	draggingFiles := ui.NewSignal(false).OwnedWrite()
	pane := ui.Column().
		Key("sidecar-file-tree-pane").
		Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))

	pane.OnFileDragOver(func(over bool) {
		draggingFiles.Set(over)
	})
	pane.OnFileDrop(func(files []string) {
		draggingFiles.Set(false)
		if len(files) > 0 {
			snap := p.snapshot()
			p.uploadDroppedLocalPaths(snap, p.defaultParentDir(snap), files)
		}
	})

	pane.Children(func() {
		ui.Dynamic(func() {
			_ = p.store.SidecarSig().Get()
			_ = p.store.ActiveSessionSig().Get()
			dark := p.store.DarkSig().Get()
			query := p.fileQuerySig().Get()
			p.localRev().Track()

			pal := theme.For(dark)
			snap := p.snapshot()
			mode := p.effectiveFileSearchMode()
			trimmed := strings.TrimSpace(query)
			if mode == "content" && trimmed != "" {
				p.renderContentSearchResults(pal, trimmed)
			} else {
				p.renderFileTree(pal, snap, c)
			}
		})

		ui.Show(draggingFiles.Get, func() {
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				ui.Column().
					Key("sidecar-file-drop-overlay").
					Style(style.Position(style.Absolute), style.Width(style.Fill), style.Height(style.Fill), style.Padding(10)).
					Children(func() {
						ui.Column().
							Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Radius(10), style.Background(pal.BlueSoft), style.BorderWidth(2), style.BorderColor(pal.Blue)).
							Children(func() {
								if svg := theme.Icon("arrow-down"); svg != nil {
									ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Blue), style.Rotate(180))
								}
								ui.Text("松开鼠标上传文件到当前目录").
									Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Blue))
							})
					})
			})
		})
	})
}

func (p *Panel) renderFileSearchBar() {
	borderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Border }
	cardBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }
	inkFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Ink }
	subtleFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Subtle }
	mutedFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Muted }

	placeholderFn := func() string {
		p.localRev().Track()
		if p.effectiveFileSearchMode() == "content" {
			return "搜索工作区文本内容并跳转到行..."
		}
		return "筛选或搜索工作区文件..."
	}

	ui.Row().
		Key("sidecar-file-search-bar").
		Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.BorderColor(borderFn), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().
				Style(style.Grow(1), style.MinWidth(0), style.Height(28), style.Padding(0, 8), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(cardBgFn), style.BorderWidth(1), style.BorderColor(borderFn)).
				Children(func() {
					if svg := theme.Icon("search"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(13), style.TextColor(subtleFn))
					}
					ui.TextInputBase(p.fileQuerySig()).
						Placeholder(placeholderFn).
						Style(style.Grow(1), style.FontSize(12.5), style.TextColor(inkFn), style.PlaceholderColor(subtleFn)).
						Label("搜索文件")
					ui.Show(func() bool {
						return p.fileQuerySig().Get() != ""
					}, func() {
						clearBtn := ui.Box().
							Style(style.Width(18), style.Height(18), style.Align(style.Center), style.Justify(style.Center), style.Radius(4), style.Cursor(style.CursorPointer)).
							Label("清除搜索").
							Children(func() {
								if svg := theme.Icon("x"); svg != nil {
									ui.Icon(svg).Style(style.FontSize(11), style.TextColor(mutedFn))
								}
							})
						clearBtn.OnClick(func() {
							p.fileQuerySig().Set("")
						})
					})
				})

			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				p.localRev().Track()
				p.renderFileSearchModeToggle(pal)
			})
		})
}

func (p *Panel) renderNewFileBar() {
	wellBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).WellBg }
	borderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Border }
	cardBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }
	inkFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Ink }
	subtleFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Subtle }
	orangeFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Orange }
	orangeBorderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Orange.Alpha(0.55) }

	submitNewFile := func() {
		snap := p.snapshot()
		rel := strings.TrimSpace(strings.ReplaceAll(p.newFilePathSig().Peek(), `\`, "/"))
		rel = strings.TrimLeft(rel, "/")
		if rel == "" {
			p.store.PushToast("请输入文件名或相对路径", state.ToastWarning, 2500*time.Millisecond)
			return
		}
		for _, seg := range strings.Split(rel, "/") {
			if seg == ".." {
				p.store.PushToast("路径不能包含上级目录 ..", state.ToastWarning, 2500*time.Millisecond)
				return
			}
		}
		fullPath := resolveFullPath(snap.workspace, rel)
		p.newFileOpenSig().Set(false)
		p.newFilePathSig().Set("")
		p.codeForceReload = true
		p.mu.Lock()
		p.fileContentCache[fullPath] = ""
		p.fileRequested[fullPath] = true
		p.mu.Unlock()
		doc := p.ensureFileDoc(fullPath)
		doc.mdMode.Set("source")
		doc.forceReload = true
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = fullPath
			st.Sidecar.SelectedFileContent = ""
			st.Sidecar.Error = ""
		})
		p.OpenTab(SidecarFileTab(fullPath))
		if p.canWriteFile() {
			p.createWorkspaceFile(snap, fullPath)
		} else {
			p.store.PushToast("已创建本地草稿: "+pathBase(fullPath), state.ToastInfo, 2500*time.Millisecond)
		}
	}

	ui.Row().
		Key("sidecar-new-file-bar").
		Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(wellBgFn), style.BorderColor(borderFn), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().
				Style(style.Grow(1), style.MinWidth(0), style.Height(28), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(7), style.Background(cardBgFn), style.BorderWidth(1), style.BorderColor(orangeBorderFn)).
				Children(func() {
					if svg := theme.Icon("file-code"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(orangeFn))
					}
					ui.TextInputBase(p.newFilePathSig()).
						Placeholder("相对路径，如 notes/plan.md").
						OnSubmit(func() {
							submitNewFile()
						}).
						Style(style.Grow(1), style.Font("monospace"), style.FontSize(12), style.TextColor(inkFn), style.PlaceholderColor(subtleFn)).
						Label("新建文件路径")
				})

			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				createBtn := braunPrimaryKeycap(pal, "plus", "创建", "创建并打开新文件", true, false)
				createBtn.OnClick(func() {
					submitNewFile()
				})

				cancelBtn := compactKeycap(pal, "", "取消", "取消新建文件", false)
				cancelBtn.OnClick(func() {
					p.newFileOpenSig().Set(false)
					p.newFilePathSig().Set("")
				})
			})
		})
}

func (p *Panel) renderFileTree(pal theme.Palette, snap panelSnapshot, c *ui.Context) {
	query := strings.TrimSpace(p.fileQuerySig().Peek())
	p.mu.Lock()
	remoteResults := append([]api.FileTreeEntry(nil), p.searchResults...)
	searchActive := p.searchActive && p.searchQuerySent == query
	searchLoading := p.searchLoading
	dirLoading := make(map[string]bool, len(p.dirLoading))
	for k, v := range p.dirLoading {
		if v {
			dirLoading[k] = true
		}
	}
	p.mu.Unlock()

	var rows []flatTreeRow
	if query != "" {
		rows = p.buildFilteredRows(snap.sidecar.FileTree.Items, remoteResults, searchActive, query)
	} else {
		rows = p.flattenTree(snap.sidecar.FileTree.Items, 0)
	}

	if len(rows) == 0 {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(20, 16), style.Gap(8)).Children(func() {
			if snap.sidecar.Loading || searchLoading {
				theme.LiveSpinner(pal, 20)
				ui.Text("正在加载工作区文件...").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
				return
			}
			if snap.sidecar.Error != "" && query == "" {
				if svg := theme.Icon("alert-triangle"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Red))
				}
				ui.Text(snap.sidecar.Error).Style(style.FontSize(12), style.TextColor(pal.Muted))
				retryBtn := compactKeycap(pal, "refresh", "重试加载", "重新加载工作区文件树", true)
				retryBtn.OnClick(func() {
					if p.canFetch() {
						p.fetchFileTree(snap)
					}
				})
				return
			}
			if svg := theme.Icon("folder"); svg != nil {
				ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Subtle))
			}
			msg := "暂无工作区文件"
			if query != "" {
				msg = fmt.Sprintf("未找到匹配 “%s” 的文件", query)
			}
			ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(pal.Muted))
			if query == "" {
				ui.Row().Style(style.Gap(6), style.Padding(4, 0, 0, 0), style.Align(style.Center)).Children(func() {
					nf := compactKeycap(pal, "plus", "新建文件", "在当前目录新建文件", false)
					nf.OnClick(func() {
						p.openNewFileModal(snap, p.defaultParentDir(snap))
					})
					nd := compactKeycap(pal, "folder", "新建文件夹", "在当前目录新建文件夹", false)
					nd.OnClick(func() {
						p.openNewFolderModal(snap, p.defaultParentDir(snap))
					})
				})
			}
		})
		return
	}

	gitMap := buildGitStatusMap(snap)
	ui.ScrollView().Key("sidecar-file-tree-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(4, 6), style.Gap(1)).Children(func() {
			for _, r := range rows {
				p.renderFileTreeRow(pal, snap, r, query != "", dirLoading[r.entry.Path], gitMap, c)
			}
		})
	})
}

func (p *Panel) renderFileTreeRow(
	pal theme.Palette,
	snap panelSnapshot,
	row flatTreeRow,
	showRelPath bool,
	isLoadingDir bool,
	gitMap map[string]string,
	c *ui.Context,
) {
	entry := row.entry
	selected := (!entry.IsDir && snap.sidecar.SelectedFilePath != "" &&
		(snap.sidecar.SelectedFilePath == entry.Path ||
			displayRelPath(snap.workspace, snap.sidecar.SelectedFilePath) == displayRelPath(snap.workspace, entry.Path))) ||
		(p.selectedTreePath != "" && sameNormalizedPath(p.selectedTreePath, entry.Path))
	expanded := entry.IsDir && p.expandedDirs[entry.Path]
	gitStatus := ""
	if !entry.IsDir {
		gitStatus = lookupGitStatusBadge(gitMap, snap.workspace, entry.Path)
	}

	rowHovered := ui.NewSignal(false).OwnedWrite()
	menuOpen := ui.NewSignal(p.openFileTreeMenuPath != "" && p.openFileTreeMenuPath == entry.Path).OwnedWrite()
	showActions := ui.NewMemo(func() bool {
		return rowHovered.Get() || menuOpen.Get()
	})

	// Track menu open state in Panel without bumping localRev so opening/closing
	// the popover menu never remounts the row or prematurely dismisses the menu.
	ui.Watch(menuOpen.Get, func(open, _ bool) {
		if open {
			p.openFileTreeMenuPath = entry.Path
		} else if p.openFileTreeMenuPath == entry.Path {
			p.openFileTreeMenuPath = ""
		}
	})
	ui.OnCleanup(func() {
		if p.openFileTreeMenuPath == entry.Path {
			p.openFileTreeMenuPath = ""
		}
	})

	rowMenu := func(m *ui.Menu) {
		applySidecarMenuStyle(m, pal)
		p.selectedTreePath = entry.Path
		p.buildFileEntryMenu(m, snap, entry, expanded, c)
	}

	indent := float32(8 + row.depth*14)
	rowBgFn := func() style.Color {
		if selected {
			return pal.SelectedBg
		}
		if showActions.Get() {
			return pal.CardHover
		}
		return style.Transparent
	}

	rowEl := ui.Row().
		Key("ftree-"+entry.Path).
		Style(
			style.Width(style.Fill), style.Height(28),
			style.Padding(0, 6, 0, indent), style.Gap(6),
			style.Align(style.Center), style.Radius(6),
			style.Background(rowBgFn),
			style.Cursor(style.CursorPointer),
		).
		Label(entry.Name).
		PopoverMenu(rowMenu)

	rowEl.OnHover(func(in bool) {
		rowHovered.Set(in)
	})
	rowEl.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 {
			p.selectedTreePath = entry.Path
		}
	})

	rowEl.Children(func() {
		// Left Braun orange indicator on selected item.
		if selected {
			ui.Box().Style(style.Width(2.5), style.Height(14), style.Radius(2), style.Background(pal.Orange), style.NoShrink(true))
		}

		// Folder chevron or spacer.
		if entry.IsDir {
			chevName := "chevron-right"
			if expanded {
				chevName = "chevron-down"
			}
			if svg := theme.Icon(chevName); svg != nil {
				ui.Icon(svg).Style(style.FontSize(11), style.TextColor(pal.Subtle))
			}
		} else {
			ui.Box().Style(style.Width(11), style.NoShrink(true))
		}

		// File / folder crisp SVG icon.
		iconName, iconCol := fileEntryIcon(entry, expanded, pal)
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(style.FontSize(14), style.TextColor(iconCol))
		}

		// Name (and optional parent dir when searching).
		nameCol := pal.Ink
		nameWeight := 450
		if entry.IsDir {
			nameWeight = 560
		}
		if selected {
			nameWeight = 620
		}
		ui.Text(entry.Name).
			Style(style.FontSize(12.5), style.FontWeight(style.Weight(nameWeight)), style.TextColor(nameCol), style.NoWrap(true), style.Ellipsis("…"), style.Shrink(1))

		if showRelPath {
			if dir := pathDir(displayRelPath(snap.workspace, entry.Path)); dir != "" {
				ui.Text(dir).
					Style(style.FontSize(11), style.TextColor(pal.Subtle), style.NoWrap(true), style.Grow(1)).TruncateStart()
			}
		} else {
			ui.Box().Style(style.Grow(1))
		}

		// Git status badge (hidden while hover actions are shown).
		if gitStatus != "" {
			ui.Show(func() bool { return !showActions.Get() }, func() {
				lbl, fg, bg := gitStatusBadgeStyle(gitStatus, pal)
				ui.Box().
					Style(style.Padding(0.5, 4), style.Radius(4), style.Background(bg), style.NoShrink(true)).
					Children(func() {
						ui.Text(lbl).Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(fg), style.NoWrap(true))
					})
			})
		}

		// Hover actions stay mounted while pointer hovers row OR popover menu is open.
		ui.Show(showActions, func() {
			if entry.IsDir {
				addBtn := ui.ButtonBase().
					Key("ftree-add-"+entry.Path).
					Style(
						style.Width(20), style.Height(20), style.Radius(4),
						style.Align(style.Center), style.Justify(style.Center),
						style.Hover(style.Background(pal.SelectedBg)),
						style.Cursor(style.CursorPointer), style.NoShrink(true),
					).
					Label("新建于·" + entry.Name).
					Tooltip("在此目录新建文件")
				addBtn.Children(func() {
					if svg := theme.Icon("plus"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(11), style.TextColor(pal.Muted))
					}
				})
				addBtn.OnClick(func() {
					p.selectedTreePath = entry.Path
					p.openNewFileModal(snap, resolveFullPath(snap.workspace, entry.Path))
				})
			} else {
				qBtn := ui.ButtonBase().
					Key("ftree-quote-"+entry.Path).
					Style(
						style.Width(20), style.Height(20), style.Radius(4),
						style.Align(style.Center), style.Justify(style.Center),
						style.Hover(style.Background(pal.SelectedBg)),
						style.Cursor(style.CursorPointer), style.NoShrink(true),
					).
					Label("引用·" + entry.Name).
					Tooltip("引用到对话输入框")
				qBtn.Children(func() {
					if svg := theme.Icon("at-sign"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(11), style.TextColor(pal.Muted))
					}
				})
				qBtn.OnClick(func() {
					p.selectedTreePath = entry.Path
					p.quoteFilePathToComposer(snap, resolveFullPath(snap.workspace, entry.Path))
				})
			}

			moreBtn := ui.ButtonBase().
				Key("ftree-more-"+entry.Path).
				Style(
					style.Width(20), style.Height(20), style.Radius(4),
					style.Align(style.Center), style.Justify(style.Center),
					style.Background(func() style.Color {
						if menuOpen.Get() {
							return pal.SelectedBg
						}
						return style.Transparent
					}),
					style.Hover(style.Background(pal.SelectedBg)),
					style.Cursor(style.CursorPointer), style.NoShrink(true),
				).
				Label("操作·" + entry.Name).
				Tooltip("更多操作")
			moreBtn.Children(func() {
				if svg := theme.Icon("more-horizontal"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
				}
			})
			btnOpts := sidecarPopoverMenuButtonOptions(pal)
			btnOpts.Open = menuOpen
			moreBtn.PopoverMenuButton(rowMenu, btnOpts)
		})

		ui.Show(func() bool { return !showActions.Get() }, func() {
			if isLoadingDir {
				theme.LiveSpinner(pal, 12)
			} else if !entry.IsDir && entry.Size > 0 {
				ui.Text(formatByteSize(entry.Size)).
					Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.NoWrap(true), style.NoShrink(true))
			}
		})
	})

	rowEl.OnClick(func() {
		p.selectedTreePath = entry.Path
		if entry.IsDir {
			nextExpanded := !expanded
			p.expandedDirs[entry.Path] = nextExpanded
			p.localRev().Bump()
			if nextExpanded && entry.Children == nil && p.canFetch() {
				p.fetchSubdir(snap, entry.Path)
			}
		} else {
			p.localRev().Bump()
			p.selectFile(snap, entry.Path)
		}
	})
}

func (p *Panel) isHeavyViewerPluginEnabled(spec plugins_host.ViewerSpec) bool {
	if p == nil || p.store == nil {
		return true
	}
	pid := strings.TrimSpace(spec.PluginID)
	if pid == "" {
		switch spec.Kind {
		case plugins_host.KindPDF:
			pid = "pdf-viewer"
		case plugins_host.KindHTML:
			pid = "html-viewer"
		case plugins_host.KindVideo:
			pid = "video-viewer"
		case plugins_host.KindAudio:
			pid = "audio-viewer"
		case plugins_host.KindDrawIO:
			pid = "drawio-viewer"
		case plugins_host.KindExcalidraw:
			pid = "excalidraw-viewer"
		case plugins_host.KindThree:
			pid = "three-viewer"
		}
	}
	if pid == "" {
		return true
	}
	return p.store.IsPluginEnabled(pid)
}

func (p *Panel) selectFile(snap panelSnapshot, filePath string) {
	filePath = canonicalSidecarFilePath(snap.workspace, filePath)
	fullPath := resolveFullPath(snap.workspace, filePath)
	if spec, ok := plugins_host.ViewerSpecForFile(filePath, fullPath, snap.sessionID, snap.connectionID); ok && p.isHeavyViewerPluginEnabled(spec) {
		p.setPreviewSpec(spec)
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = filePath
		})
		p.OpenTab(state.SidecarPreview)
		// Keep raw text warm for text-based heavy formats if the user returns to 文件.
		if p.canFetch() && isTextInspectableHeavyKind(spec.Kind) {
			p.fetchFileContent(snap, filePath)
		}
		return
	}
	// Native raster image files open directly in the Sidecar Image Viewer tab via ReadFileBytes.
	if isImageFile(filePath) {
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = filePath
			st.Sidecar.SelectedFileContent = ""
			st.Sidecar.Error = ""
		})
		p.OpenTab(SidecarFileTab(filePath))
		p.mu.Lock()
		_, hasImg := p.imageCache[filePath]
		loadingImg := p.imageLoadingMap[filePath]
		p.mu.Unlock()
		if !hasImg && !loadingImg {
			p.fetchImageFile(snap, filePath)
		}
		return
	}
	// Known binary executables / archives / libraries must never be downloaded into
	// the text code editor — open directly as a clean binary info card tab.
	if isKnownBinaryFile(filePath) {
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = filePath
			st.Sidecar.SelectedFileContent = ""
			st.Sidecar.Error = ""
		})
		p.OpenTab(SidecarFileTab(filePath))
		return
	}
	// Open clicked file as its own dedicated full-height Sidecar tab right beside the File Tree tab!
	p.mu.Lock()
	_, alreadyCached := p.fileContentCache[filePath]
	if !alreadyCached {
		p.fileRequested[filePath] = true
	}
	p.mu.Unlock()
	p.store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = filePath
		if !alreadyCached {
			st.Sidecar.SelectedFileContent = ""
		}
		st.Sidecar.Error = ""
	})
	p.OpenTab(SidecarFileTab(filePath))
	if p.canFetch() {
		p.fetchFileContent(snap, filePath)
	}
}

func (p *Panel) resolvedFileContent(snap panelSnapshot, filePath string) (content string, fileLoading bool) {
	p.mu.Lock()
	cached, hasCached := p.fileContentCache[filePath]
	fileLoading = p.fileLoadingMap[filePath] || (p.fileLoading && snap.sidecar.SelectedFilePath == filePath)
	p.mu.Unlock()
	if hasCached {
		return cached, fileLoading
	}
	if !isKnownBinaryFile(filePath) && snap.sidecar.SelectedFilePath == filePath {
		return snap.sidecar.SelectedFileContent, fileLoading
	}
	return "", fileLoading
}

func (p *Panel) liveDocContent(doc *openFileDoc, filePath string) string {
	if doc != nil && !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil {
		return bufferContent(doc.editorState.Buffer)
	}
	content, _ := p.resolvedFileContent(p.snapshot(), filePath)
	return content
}

type fileDocSyncKey struct {
	selPath      string
	selContent   string
	workspace    string
	sessionID    string
	connectionID string
	dark         bool
	rev          uint64
}

type fileDocFindKey struct {
	open       bool
	query      string
	caseSens   bool
	reading    bool
	bufVersion uint64
	dark       bool
	rev        uint64
}

type fileViewerBodyKey struct {
	loading     bool
	binary      bool
	mode        string // "preview" | "split" | "source"
	editorState *editor.State
}

// renderFileViewerTab renders an independent full-height file tab ("file:<path>")
// matching real Astrorder's MonacoViewer.tsx 1:1:
//   - Single sleek 40px header: filename + dirty dot + locate-in-tree + Markdown mode toggle (阅读 | 分栏 | 源码) + 保存/还原 + 刷新 + 打开 + 复制路径
//   - Markdown files (.md/.markdown) default to Reading View with left collapsible 目录 (TOC outline)
//   - Code files & Markdown Source mode render the full-height editable ui/editor with syntax highlighting & Ctrl+S save.
func (p *Panel) renderFileViewerTab(filePath string, c *ui.Context) {
	filePath = canonicalSidecarFilePath(p.snapshot().workspace, filePath)
	if isImageFile(filePath) {
		p.renderImageViewerTab(filePath, c)
		return
	}
	if isNativeSheetFile(filePath) {
		forcedWebMemo := ui.NewMemo(func() bool {
			p.localRev().Track()
			return p.isSheetWebViewForced(filePath)
		})
		ui.DynamicOn(forcedWebMemo.Get, func(forcedWeb bool) {
			if !forcedWeb {
				p.renderNativeSheetViewer(filePath, c)
				return
			}
			p.renderTextOrBinaryFileTab(filePath, c)
		})
		return
	}
	p.renderTextOrBinaryFileTab(filePath, c)
}

func (p *Panel) renderTextOrBinaryFileTab(filePath string, c *ui.Context) {
	doc := p.ensureFileDoc(filePath)

	// Synchronize editor state, saved baseline, options, context menu, and pending line jumps off-build.
	ui.Watch(func() fileDocSyncKey {
		sc := p.trackedSidecar()
		_, sessID, sessWS, sessConn := p.trackedSessionMeta()
		dark := p.store.DarkSig().Get()
		rev := p.localRev().Sig().Get()
		return fileDocSyncKey{
			selPath:      sc.SelectedFilePath,
			selContent:   sc.SelectedFileContent,
			workspace:    sessWS,
			sessionID:    sessID,
			connectionID: sessConn,
			dark:         dark,
			rev:          rev,
		}
	}, func(cur, _ fileDocSyncKey) {
		pal := theme.For(cur.dark)
		snap := p.snapshot()
		fullPath := resolveFullPath(snap.workspace, filePath)

		p.mu.Lock()
		content, hasCached := p.fileContentCache[filePath]
		cachedMtime := p.fileMtimeCache[filePath]
		fileLoading := p.fileLoadingMap[filePath] || (p.fileLoading && snap.sidecar.SelectedFilePath == filePath)
		var savedApplied bool
		var savedRes savedDocResult
		if p.pendingSavedDocs != nil {
			if res, ok := p.pendingSavedDocs[filePath]; ok {
				savedApplied = true
				savedRes = res
				delete(p.pendingSavedDocs, filePath)
			}
		}
		if !savedApplied && p.codeHasSavedRes && p.codeSavedPath == filePath {
			savedApplied = true
			savedRes = savedDocResult{content: p.codeSavedContent}
			p.codeHasSavedRes = false
		}
		p.mu.Unlock()

		if !hasCached && !isKnownBinaryFile(filePath) && sameNormalizedPath(snap.sidecar.SelectedFilePath, filePath) {
			content = snap.sidecar.SelectedFileContent
		}

		if savedApplied {
			doc.origContent = savedRes.content
			doc.lastStoreContent = savedRes.content
			if savedRes.mtimeMs > 0 {
				doc.origMtimeMs = savedRes.mtimeMs
			}
			if savedRes.sha256 != "" {
				doc.origSHA256 = savedRes.sha256
			} else {
				doc.origSHA256 = sha256HexString(savedRes.content)
			}
			if doc.editorState != nil {
				doc.editorState.DiffBase = editor.NewBuffer(savedRes.content)
				if doc.editorState.Buffer != nil && bufferContent(doc.editorState.Buffer) == savedRes.content {
					doc.editorState.Buffer.MarkSaved()
				}
				doc.editorState.Refresh()
			}
		}
		if cachedMtime > 0 && !doc.isDirty() {
			doc.origMtimeMs = cachedMtime
		}

		p.syncFileDocEditor(pal, doc, filePath, content, c)

		// Apply live editor display options & Refresh() so changes take effect without remounting editor.View.
		if !doc.binary && doc.editorState != nil {
			doc.editorState.ReadOnly = false
			doc.editorState.SoftWrap = p.codeWrap
			doc.editorState.LineNumbers = p.codeLineNumbers
			doc.editorState.Font = editor.Font{Family: "monospace", Size: p.effectiveCodeFontSize()}
			doc.editorState.Theme = p.editorTheme(pal)
			langName := "Plain Text"
			if doc.editorState.Buffer != nil {
				if l := doc.editorState.Buffer.Language(); l != nil && l.Name != "" {
					langName = l.Name
				}
			}
			p.attachEditorContextMenu(snap, doc, filePath, fullPath, langName, c)
			doc.editorState.Refresh()
		}

		// Apply any pending exact line jump queued via OpenFile("file.go#L42") / OpenFileAtLine.
		if jump, hasJump := p.pendingLineJumpFor(filePath); hasJump && jump.line > 0 && jump.seq != doc.appliedLineSeq {
			if !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil && (content != "" || !fileLoading) {
				if isMarkdownFile(filePath) {
					doc.mdMode.Set("source")
				}
				lineCount := doc.editorState.Buffer.LineCount()
				if lineCount < 1 {
					lineCount = 1
				}
				startLine := jump.line
				if startLine > lineCount {
					startLine = lineCount
				}
				endLine := jump.endLine
				if endLine < startLine {
					endLine = startLine
				}
				if endLine > lineCount {
					endLine = lineCount
				}
				doc.editorState.GoTo(editor.Pos{Line: startLine - 1, Col: 0})
				doc.editorState.ScrollTo(startLine - 1)
				doc.editorState.LineBackgrounds = []editor.LineBackground{{
					First: startLine - 1,
					Last:  endLine - 1,
					Color: pal.OrangeSoft,
				}}
				doc.editorState.Refresh()
				doc.appliedLineSeq = jump.seq
			}
		}

		// Keep legacy single-file pointers in sync with the active file tab for external inspection helpers.
		p.codePath = doc.path
		p.codeOrigContent = doc.origContent
		p.codeLastStoreContent = doc.lastStoreContent
		p.codeBinary = doc.binary
		p.codeState = doc.editorState
	})

	// Keep in-file Find matches and editor highlights synchronized whenever find inputs or buffer change.
	ui.Watch(func() fileDocFindKey {
		dark := p.store.DarkSig().Get()
		rev := p.localRev().Sig().Get()
		var ver uint64
		if !doc.binary && doc.editorState != nil {
			ver = doc.editorState.Version()
		}
		isMD := !doc.binary && isMarkdownFile(filePath)
		return fileDocFindKey{
			open:       doc.findOpen.Get(),
			query:      doc.findQuery.Get(),
			caseSens:   doc.findCaseSensitive.Get(),
			reading:    isMD && isReadingModeStr(doc.mdMode.Get()),
			bufVersion: ver,
			dark:       dark,
			rev:        rev,
		}
	}, func(cur, _ fileDocFindKey) {
		if doc.binary {
			return
		}
		pal := theme.For(cur.dark)
		p.syncDocFindMatches(pal, doc, p.liveDocContent(doc, filePath), cur.reading)
	})

	// Active file tab keyboard shortcuts (Cmd/Ctrl+S, F, G, =, -, and Esc when Find/Goto open).
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if !doc.binary && !p.isCodeSaving() {
			cur := p.liveDocContent(doc, filePath)
			p.triggerSave(p.snapshot(), filePath, cur, cur != doc.origContent)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if !doc.binary {
			doc.findOpen.Set(true)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyG, func() {
		if !doc.binary {
			doc.gotoLineOpen.Set(!doc.gotoLineOpen.Peek())
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyEqual, func() {
		if !doc.binary {
			p.adjustCodeFontSize(1.0)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyMinus, func() {
		if !doc.binary {
			p.adjustCodeFontSize(-1.0)
		}
	})

	findOrGotoOpen := ui.NewMemo(func() bool {
		p.localRev().Track()
		return !doc.binary && (doc.findOpen.Get() || doc.gotoLineOpen.Get())
	})
	ui.Show(findOrGotoOpen, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			if doc.findOpen.Peek() {
				doc.findOpen.Set(false)
				doc.findReplaceOpen.Set(false)
			}
			if doc.gotoLineOpen.Peek() {
				doc.gotoLineOpen.Set(false)
			}
		})
	})

	dirtyMemo := ui.NewMemo(func() bool {
		p.localRev().Track()
		if doc.binary || doc.editorState == nil || doc.editorState.Buffer == nil {
			return false
		}
		_ = doc.editorState.Version()
		return doc.isDirty()
	})

	cardBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }

	ui.Column().
		Key("sidecar-file-viewer-"+filePath).
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Background(cardBgFn)).
		Children(func() {
			// 1. Single crisp 40px File Header Toolbar matching real Astrorder MonacoViewer.tsx
			ui.Dynamic(func() {
				dark := p.store.DarkSig().Get()
				_ = p.store.ActiveSessionSig().Get()
				_ = p.store.PluginsSig().Get()
				dirty := dirtyMemo.Get()
				mode := doc.mdMode.Get()
				findOpen := doc.findOpen.Get()
				p.localRev().Track()

				pal := theme.For(dark)
				snap := p.snapshot()
				fullPath := resolveFullPath(snap.workspace, filePath)
				codeSaving := p.isCodeSaving()
				langName := "Plain Text"
				if !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil {
					if l := doc.editorState.Buffer.Language(); l != nil && l.Name != "" {
						langName = l.Name
					}
				}
				heavySpec, isHeavy := plugins_host.ViewerSpecForFile(filePath, fullPath, snap.sessionID, snap.connectionID)
				isMD := !doc.binary && isMarkdownFile(filePath)
				isReadingMode := isMD && isReadingModeStr(mode)

				ui.Row().
					Key("sidecar-code-toolbar").
					Style(style.Height(40), style.Width(style.Fill), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Text(pathBase(filePath)).
							Style(style.FontSize(12.5), style.FontWeight(620), style.TextColor(pal.Ink), style.NoWrap(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(32)).
							Tooltip(fullPath)

						if !doc.binary && !isMD {
							p.renderLanguageSelectorPill(pal, doc, langName)
						}

						if dirty {
							ui.Box().
								Key("sidecar-code-dirty-badge").
								Style(style.Padding(1.5, 5), style.Radius(99), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange.Alpha(0.45)), style.NoShrink(true)).
								Children(func() {
									ui.Text("● 未保存").
										Style(style.FontSize(10), style.FontWeight(700), style.TextColor(pal.Orange), style.NoWrap(true))
								})
						}

						ui.Box().Style(style.Grow(1), style.MinWidth(2))

						// Locate in File Tree icon button
						locateBtn := iconKeycapSized(pal, "folder", "在文件树中定位", "在文件树中定位", false, 24)
						locateBtn.OnClick(func() {
							p.revealFileInTree(snap, filePath)
						})

						// Markdown Reading / Split / Source segmented switcher
						if isMD {
							ui.Row().
								Key("sidecar-md-mode-seg").
								Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true)).
								Children(func() {
									for _, opt := range []struct {
										val   string
										label string
										tip   string
									}{
										{"preview", "阅读", "Markdown 渲染阅读视图"},
										{"split", "分栏", "左侧源码编辑 · 右侧实时渲染预览"},
										{"source", "源码", "Markdown 源码编辑器"},
									} {
										optVal := opt.val
										active := mode == optVal || (optVal == "preview" && mode == "")
										txtCol := pal.Muted
										w := 500
										btnAttrs := []style.Attr{
											style.Height(22), style.Padding(0, 7), style.Radius(5),
											style.Align(style.Center), style.Justify(style.Center),
											style.Cursor(style.CursorPointer), style.NoShrink(true),
										}
										if active {
											btnAttrs = append(btnAttrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
											txtCol = pal.Ink
											w = 620
										} else {
											btnAttrs = append(btnAttrs, style.Hover(style.Background(pal.CardHover)))
										}
										mBtn := ui.ButtonBase().
											Key("sidecar-md-mode-" + optVal).
											Style(btnAttrs...).
											Label(opt.label).
											Tooltip(opt.tip).
											Checked(active)
										mBtn.Children(func() {
											ui.Text(opt.label).Style(style.FontSize(11.5), style.FontWeight(style.Weight(w)), style.TextColor(txtCol), style.NoWrap(true))
										})
										mBtn.OnClick(func() {
											doc.mdMode.Set(optVal)
										})
									}
								})
						} else if isHeavy {
							prevBtn := compactKeycap(pal, "eye", "打开预览", "在重型预览标签页中打开 ("+plugins_host.KindDisplayLabel(heavySpec.Kind)+")", true)
							prevBtn.OnClick(func() {
								p.setPreviewSpec(heavySpec)
								p.OpenTab(state.SidecarPreview)
							})
						} else if !doc.binary && (isMermaidFile(filePath) || isSVGFile(filePath)) {
							diagBtn := compactKeycap(pal, "eye", "图表预览", "打开 Mermaid / SVG 可视化预览", true)
							diagBtn.OnClick(func() {
								p.openRichDiagramPreview(snap, filePath, p.liveDocContent(doc, filePath))
							})
						} else if !doc.binary && isSQLFile(filePath) && p.store.IsPluginEnabled("dbx-viewer") {
							dbxBtn := compactKeycap(pal, "database", "在 DBX 打开", "在右侧 DBX 数据库工作台打开此 SQL 文件", false)
							dbxBtn.OnClick(func() {
								p.OpenDBXWithSQL(pathBase(filePath), p.liveDocContent(doc, filePath))
							})
						}

						// In-file Find button (Ctrl+F)
						if !doc.binary {
							findBtn := iconKeycapSized(pal, "search", "查找", "在当前文件中查找 (Ctrl+F)", findOpen, 24)
							findBtn.OnClick(func() {
								next := !doc.findOpen.Peek()
								doc.findOpen.Set(next)
								if !next {
									doc.findReplaceOpen.Set(false)
								}
							})
						}

						// Quote selection or current file to Chat Composer
						quoteBtn := iconKeycapSized(pal, "at-sign", "引用到对话", "将选中片段或当前文件引用到对话输入框", false, 24)
						quoteBtn.OnClick(func() {
							sel := ""
							startLine, endLine := 0, 0
							if !doc.binary && !isReadingMode && doc.editorState != nil && doc.editorState.Buffer != nil {
								sel = doc.editorState.SelectedText()
								if sel != "" {
									s := doc.editorState.Selection()
									lo, hi := s.Anchor, s.Head
									if lo > hi {
										lo, hi = hi, lo
									}
									startLine = doc.editorState.Buffer.Pos(lo).Line + 1
									endLine = doc.editorState.Buffer.Pos(hi).Line + 1
								}
							}
							p.quoteSelectionOrFileToComposer(snap, filePath, sel, langName, startLine, endLine)
						})

						// Save & Revert buttons
						if !doc.binary {
							saveLabel := "保存"
							if codeSaving {
								saveLabel = "保存中…"
							}
							saveBtn := braunPrimaryKeycap(pal, "check", saveLabel, "保存文件修改 (Ctrl+S)", dirty, codeSaving)
							saveBtn.OnClick(func() {
								if !p.isCodeSaving() {
									cur := p.liveDocContent(doc, filePath)
									p.triggerSave(p.snapshot(), filePath, cur, cur != doc.origContent)
								}
							})
							if dirty {
								revertBtn := compactKeycap(pal, "refresh", "还原", "放弃未保存修改并还原到上次保存内容", false)
								revertBtn.OnClick(func() {
									if !p.isCodeSaving() {
										p.revertFileDoc(doc, filePath)
									}
								})
							}
						}

						// Soft-wrap toggle in code / source / split mode
						if !doc.binary && !isReadingMode {
							wrapBtn := compactKeycap(pal, "", "换行", "切换自动换行", p.codeWrap)
							wrapBtn.OnClick(func() {
								p.codeWrap = !p.codeWrap
								p.localRev().Bump()
							})
						}

						// Reload file (hidden for known binary files that are never fetched as text)
						if !isKnownBinaryFile(filePath) {
							reloadBtn := iconKeycapSized(pal, "refresh", "重新加载", "重新读取文件内容", false, 24)
							reloadBtn.OnClick(func() {
								if p.canFetch() {
									if doc.isDirty() {
										p.openReloadConfirmModal(snap, filePath)
										return
									}
									doc.forceReload = true
									p.fetchFileContent(snap, filePath)
								}
							})
						}

						// Copy path
						copyBtn := iconKeycapSized(pal, "copy", "复制路径", "复制文件完整路径", false, 24)
						copyBtn.OnClick(func() {
							writeClipboard(c, fullPath)
							p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
						})

						// Open in OS default application
						openBtn := iconKeycapSized(pal, "external-link", "打开", "使用系统默认程序打开", false, 24)
						openBtn.OnClick(func() {
							p.openInDefaultAppForSnap(snap, fullPath)
						})

						// Overflow menu
						p.renderFileMoreMenu(pal, snap, doc, filePath, fullPath, isReadingMode, isHeavy, heavySpec, c)
					})
			})

			// 2. Optional inline Find & Replace bar (persistent TextInputs while open).
			showFindMemo := ui.NewMemo(func() bool {
				p.localRev().Track()
				return !doc.binary && doc.findOpen.Get()
			})
			ui.Show(showFindMemo, func() {
				p.renderFileFindBar(doc, filePath)
			})

			// 3. Optional inline Go-to-Line bar (persistent TextInput while open).
			showGotoMemo := ui.NewMemo(func() bool {
				p.localRev().Track()
				if doc.binary || !doc.gotoLineOpen.Get() {
					return false
				}
				if isMarkdownFile(filePath) && isReadingModeStr(doc.mdMode.Get()) {
					return false
				}
				return true
			})
			ui.Show(showGotoMemo, func() {
				p.renderGoToLineBar(doc)
			})

			// 4. Full-height Body (keeps editor.View / markdown.View mounted across edits, cursor moves, and option toggles).
			bodyKeyMemo := ui.NewMemo(func() fileViewerBodyKey {
				_ = p.store.SidecarSig().Get()
				p.localRev().Track()
				snap := p.snapshot()
				content, fileLoading := p.resolvedFileContent(snap, filePath)
				dirty := doc.isDirty()
				mode := "source"
				if !doc.binary && isMarkdownFile(filePath) {
					m := doc.mdMode.Get()
					if isReadingModeStr(m) {
						mode = "preview"
					} else if m == "split" {
						mode = "split"
					}
				}
				return fileViewerBodyKey{
					loading:     fileLoading && content == "" && !dirty && (doc.editorState == nil || doc.editorState.Buffer == nil || doc.editorState.Buffer.Len() == 0),
					binary:      doc.binary,
					mode:        mode,
					editorState: doc.editorState,
				}
			})

			ui.DynamicOn(bodyKeyMemo.Get, func(bk fileViewerBodyKey) {
				switch {
				case bk.loading:
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
							theme.LiveSpinner(pal, 20)
							ui.Text("正在读取文件内容...").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
						})
					})
				case bk.binary:
					p.renderBinaryFileInfoCard(filePath, c)
				case bk.mode == "preview":
					p.renderMarkdownReadingView(doc, filePath, c)
				default:
					if bk.mode == "split" {
						p.renderMarkdownSplitView(doc, filePath, c)
					} else if bk.editorState != nil {
						editor.View(bk.editorState).Style(style.Grow(1), style.Width(style.Fill))
					}
					p.renderEditorStatusFooter(doc, dirtyMemo)
				}
			})
		})
}

func (p *Panel) renderBinaryFileInfoCard(filePath string, c *ui.Context) {
	ui.Dynamic(func() {
		pal := theme.For(p.store.DarkSig().Get())
		_ = p.store.ActiveSessionSig().Get()
		snap := p.snapshot()
		fullPath := resolveFullPath(snap.workspace, filePath)
		heavySpec, isHeavy := plugins_host.ViewerSpecForFile(filePath, fullPath, snap.sessionID, snap.connectionID)
		kindLabel := binaryFileKindLabel(filePath)

		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(28, 20), style.Gap(10)).Children(func() {
			ui.Box().
				Style(style.Width(46), style.Height(46), style.Radius(12), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					if svg := theme.Icon("package"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Muted))
					}
				})
			ui.Text(pathBase(filePath)).Style(style.FontSize(14), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
			ui.Box().Style(style.Padding(2, 8), style.Radius(99), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				ui.Text(kindLabel).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
			})
			ui.Text("二进制文件，无法以文本预览").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
			ui.Box().
				Style(style.MaxWidth(460), style.Padding(6, 10), style.Radius(8), style.Background(pal.CodeBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Text(fullPath).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle))
				})
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(4, 0, 0, 0), style.Wrap(true)).Children(func() {
				openDefBtn := compactKeycap(pal, "external-link", "默认应用打开", "使用系统默认程序打开该文件", true)
				openDefBtn.OnClick(func() {
					p.openInDefaultAppForSnap(snap, fullPath)
				})
				revealBtn := compactKeycap(pal, "folder-open", "打开所在文件夹", "在系统文件管理器中定位该文件", false)
				revealBtn.OnClick(func() {
					p.revealInExplorer(snap, fullPath)
				})
				dlBtn := compactKeycap(pal, "download", "下载 / 另存为", "将文件保存到本地", false)
				dlBtn.OnClick(func() {
					p.downloadWorkspaceFile(snap, filePath)
				})
				cpBtn := compactKeycap(pal, "copy", "复制路径", "复制文件完整路径", false)
				cpBtn.OnClick(func() {
					writeClipboard(c, fullPath)
					p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
				})
				if isHeavy {
					btn := compactKeycap(pal, "eye", "打开富媒体预览", "切换到重型预览标签页", false)
					btn.OnClick(func() {
						p.setPreviewSpec(heavySpec)
						p.OpenTab(state.SidecarPreview)
					})
				}
			})
		})
	})
}

func (p *Panel) renderEditorStatusFooter(doc *openFileDoc, dirtyMemo ui.Reader[bool]) {
	ui.Dynamic(func() {
		pal := theme.For(p.store.DarkSig().Get())
		dirty := dirtyMemo.Get()
		p.localRev().Track()

		codeSaving := p.isCodeSaving()
		langName := "Plain Text"
		lineCount := 0
		cursorLine := 1
		cursorCol := 1
		if doc != nil && !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil {
			_ = doc.editorState.Version()
			pos := doc.editorState.CursorPos()
			cursorLine = pos.Line + 1
			cursorCol = pos.Col + 1
			lineCount = doc.editorState.Buffer.LineCount()
			if l := doc.editorState.Buffer.Language(); l != nil && l.Name != "" {
				langName = l.Name
			}
		}

		ui.Row().
			Style(style.Height(24), style.Width(style.Fill), style.Padding(0, 10), style.Gap(8), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				switch {
				case codeSaving:
					theme.LiveSpinner(pal, 11)
					ui.Text("正在保存…").Style(style.FontSize(11), style.TextColor(pal.Orange), style.NoWrap(true))
				case dirty:
					theme.StatusDot(pal.Orange, 6)
					ui.Text("已修改 · Ctrl+S 保存").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Orange), style.NoWrap(true))
				default:
					theme.StatusDot(pal.Emerald, 6)
					ui.Text("可编辑 · Ctrl+S").Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
				}
				ui.Text(langName).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.NoWrap(true))
				ui.Box().Style(style.Grow(1))

				// Line numbers compact toggle
				lnOn := p.codeLineNumbers != editor.LineNumbersOff
				lnCol := pal.Subtle
				if lnOn {
					lnCol = pal.Muted
				}
				lnBtn := ui.ButtonBase().
					Key("sidecar-footer-linenum").
					Style(style.Padding(0, 4), style.Radius(4), style.Hover(style.Background(pal.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Label("切换行号").
					Tooltip("显示或隐藏行号")
				lnBtn.Children(func() {
					txt := "行号"
					if !lnOn {
						txt = "无行号"
					}
					ui.Text(txt).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(lnCol), style.NoWrap(true))
				})
				lnBtn.OnClick(func() {
					if lnOn {
						p.codeLineNumbers = editor.LineNumbersOff
					} else {
						p.codeLineNumbers = editor.LineNumbersOn
					}
					p.localRev().Bump()
				})

				// Compact font size indicator (A- / size / A+)
				ui.Row().Style(style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					fDec := ui.ButtonBase().
						Key("sidecar-font-dec").
						Style(style.Padding(0, 3), style.Radius(3), style.Hover(style.Background(pal.CardHover)), style.Cursor(style.CursorPointer)).
						Label("缩小字体").
						Tooltip("缩小字号 (Ctrl+-)")
					fDec.Children(func() {
						ui.Text("A-").Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.NoWrap(true))
					})
					fDec.OnClick(func() {
						p.adjustCodeFontSize(-1.0)
					})

					ui.Textf("%.0f", p.effectiveCodeFontSize()).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.NoWrap(true))

					fInc := ui.ButtonBase().
						Key("sidecar-font-inc").
						Style(style.Padding(0, 3), style.Radius(3), style.Hover(style.Background(pal.CardHover)), style.Cursor(style.CursorPointer)).
						Label("放大字体").
						Tooltip("放大字号 (Ctrl+=)")
					fInc.Children(func() {
						ui.Text("A+").Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.NoWrap(true))
					})
					fInc.OnClick(func() {
						p.adjustCodeFontSize(1.0)
					})
				})

				// Clickable Ln/Col -> opens Go-to-Line bar
				posBtn := ui.ButtonBase().
					Key("sidecar-footer-pos").
					Style(style.Padding(0, 4), style.Radius(4), style.Hover(style.Background(pal.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Label(fmt.Sprintf("Ln %d, Col %d", cursorLine, cursorCol)).
					Tooltip("点击跳转到指定行 (Ctrl+G)")
				posBtn.Children(func() {
					ui.Textf("Ln %d, Col %d", cursorLine, cursorCol).
						Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.NoWrap(true))
				})
				posBtn.OnClick(func() {
					doc.gotoLineOpen.Set(!doc.gotoLineOpen.Peek())
				})

				ui.Textf("%d 行", lineCount).
					Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.NoWrap(true))
			})
	})
}

// renderMarkdownReadingView renders real Astrorder's Markdown Reading Mode:
// collapsible left "目录" TOC outline + clean full-height rendered Markdown document
// with MyGo 1.0 FileImages, collapsible YAML/TOML frontmatter, and native #anchor scrolling.
func (p *Panel) renderMarkdownReadingView(doc *openFileDoc, filePath string, c *ui.Context) {
	tocWidthMemo := ui.NewMemo(func() float32 {
		w := p.trackedSidecar().Width
		if w <= 0 {
			w = theme.SidecarDefaultWidth
		}
		if w < 520 {
			return 152
		}
		if w >= 900 {
			return 220
		}
		return 184
	})

	ui.Row().
		Key("sidecar-md-reading-row").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			// Left TOC sidebar (reactive to headings, tocOpen, activeHeadingIdx, dark mode, width bucket).
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				tocWidth := tocWidthMemo.Get()
				tocOpen := doc.tocOpen.Get()
				activeIdx := doc.activeHeadingIdx.Get()
				p.localRev().Track()
				if doc.editorState != nil {
					_ = doc.editorState.Version()
				}
				src := p.liveDocContent(doc, filePath)
				headings := extractMarkdownHeadings(src)
				if len(headings) == 0 {
					return
				}

				if tocOpen {
					ui.Column().
						Key("sidecar-md-toc").
						Style(style.Width(tocWidth), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 1, 0, 0)).
						Children(func() {
							ui.Row().
								Style(style.Height(34), style.Width(style.Fill), style.Padding(0, 10), style.Align(style.Center), style.Justify(style.SpaceBetween), style.NoShrink(true)).
								Children(func() {
									ui.Text("目录").Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(pal.Muted), style.NoWrap(true))
									hideBtn := ui.ButtonBase().
										Key("sidecar-toc-hide").
										Style(style.Width(22), style.Height(22), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(pal.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
										Label("收起目录").
										Tooltip("收起目录")
									hideBtn.Children(func() {
										if svg := theme.Icon("panel-right-close"); svg != nil {
											ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(pal.Muted))
										}
									})
									hideBtn.OnClick(func() {
										doc.tocOpen.Set(false)
									})
								})

							ui.ScrollView().
								Key("sidecar-md-toc-scroll").
								Style(style.Grow(1), style.Width(style.Fill)).
								Children(func() {
									ui.Column().
										Style(style.Width(style.Fill), style.Padding(2, 8, 12, 8), style.Gap(2)).
										Children(func() {
											for i, h := range headings {
												idx := i
												heading := h
												active := idx == activeIdx
												indent := float32(0)
												if heading.Level == 2 {
													indent = 10
												} else if heading.Level >= 3 {
													indent = 20
												}
												txtCol := pal.Muted
												weight := 480
												rowAttrs := []style.Attr{
													style.Width(style.Fill), style.Padding(5, 8, 5, 8+indent),
													style.Radius(6), style.Align(style.Center), style.Cursor(style.CursorPointer),
												}
												if active {
													rowAttrs = append(rowAttrs, style.Background(pal.BlueSoft))
													txtCol = pal.Blue
													weight = 620
												} else {
													rowAttrs = append(rowAttrs, style.Hover(style.Background(pal.CardHover)))
												}
												rowBtn := ui.ButtonBase().
													Key(fmt.Sprintf("sidecar-toc-item-%d", idx)).
													Style(rowAttrs...).
													Label(heading.Title)
												rowBtn.Children(func() {
													ui.Text(heading.Title).
														Style(style.FontSize(11.5), style.FontWeight(style.Weight(weight)), style.TextColor(txtCol), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
												})
												rowBtn.OnClick(func() {
													doc.activeHeadingIdx.Set(idx)
													scrollMarkdownToHeading(doc, src, idx, heading.Line)
												})
											}
										})
								})
						})
					return
				}

				// Slim collapsed TOC restore toggle strip
				ui.Column().
					Key("sidecar-md-toc-collapsed").
					Style(style.Width(28), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.Align(style.Center), style.Padding(6, 0), style.BorderWidth(0, 1, 0, 0)).
					Children(func() {
						showBtn := ui.ButtonBase().
							Key("sidecar-toc-show").
							Style(style.Width(22), style.Height(22), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(pal.CardHover)), style.Cursor(style.CursorPointer)).
							Label("展开目录").
							Tooltip("展开目录")
						showBtn.Children(func() {
							if svg := theme.Icon("panel-right"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(pal.Muted))
							}
						})
						showBtn.OnClick(func() {
							doc.tocOpen.Set(true)
						})
					})
			})

			// Clean full-height Markdown document reading surface
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				_ = p.store.ActiveSessionSig().Get()
				snap := p.snapshot()
				mdOpts := p.newMarkdownOptions(pal, snap, filePath, c)
				srcFn := func() string {
					p.localRev().Track()
					if doc.editorState != nil {
						_ = doc.editorState.Version()
					}
					return p.liveDocContent(doc, filePath)
				}
				ui.ScrollView().
					Key("sidecar-md-preview-scroll-"+doc.path).
					TrackScroll(doc.previewScroll).
					Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0), style.Background(pal.CardBg)).
					Children(func() {
						ui.Column().
							Style(style.Width(style.Fill), style.Padding(22, 28, 36, 28)).
							Children(func() {
								mv := markdown.View(srcFn, mdOpts)
								mv.Style(style.Width(style.Fill))
								doc.mdView = mv
							})
					})
			})
		})
}

func (p *Panel) syncFileDocEditor(pal theme.Palette, doc *openFileDoc, filePath, content string, _ *ui.Context) {
	storeChanged := doc.lastStoreContent != content
	forceReload := doc.forceReload || p.codeForceReload
	doc.forceReload = false
	p.codeForceReload = false

	if doc.editorState != nil && !storeChanged && !forceReload {
		return
	}
	if doc.editorState != nil && !forceReload && doc.isDirty() {
		doc.lastStoreContent = content
		return
	}

	doc.origContent = content
	doc.origSHA256 = sha256HexString(content)
	doc.lastStoreContent = content
	doc.binary = isKnownBinaryFile(filePath) || looksBinary(content)
	if doc.binary {
		doc.origContent = ""
		doc.lastStoreContent = ""
		doc.editorState = nil
		return
	}

	buf := editor.NewBuffer(content)
	if doc.langOverride == "plaintext" {
		buf.SetLanguage(nil)
	} else if doc.langOverride != "" {
		if lang := editor.LanguageNamed(doc.langOverride); lang != nil {
			buf.SetLanguage(lang)
		}
	} else if lang := editor.LanguageForText(filePath, content); lang != nil {
		buf.SetLanguage(lang)
	}
	buf.MarkSaved()

	doc.editorState = &editor.State{
		Buffer:          buf,
		DiffBase:        editor.NewBuffer(content),
		ReadOnly:        false,
		LineNumbers:     p.codeLineNumbers,
		GutterDigits:    3,
		SoftWrap:        p.codeWrap,
		NoScrollPastEnd: true,
		Font:            editor.Font{Family: "monospace", Size: p.effectiveCodeFontSize()},
		LineHeight:      1.5,
		Theme:           p.editorTheme(pal),
		Label:           "代码编辑器 " + pathBase(filePath),
		OnInput: func(ev editor.InputEvent) bool {
			if ev.Kind == editor.InputKeyDown && ev.Mods == ui.Cmd && !ev.Repeat {
				switch ev.Key {
				case ui.KeyS:
					if !p.isCodeSaving() && doc.editorState != nil && doc.editorState.Buffer != nil {
						latest := bufferContent(doc.editorState.Buffer)
						p.triggerSave(p.snapshot(), filePath, latest, latest != doc.origContent)
					}
					return true
				case ui.KeyF:
					doc.findOpen.Set(true)
					return true
				case ui.KeyG:
					doc.gotoLineOpen.Set(!doc.gotoLineOpen.Peek())
					return true
				}
			}
			return false
		},
	}
}

func (p *Panel) revertFileDoc(doc *openFileDoc, filePath string) {
	if doc != nil && doc.editorState != nil && doc.editorState.Buffer != nil {
		doc.editorState.Buffer.Set(doc.origContent)
		doc.editorState.Buffer.MarkSaved()
		doc.editorState.DiffBase = editor.NewBuffer(doc.origContent)
		doc.editorState.Refresh()
	}
	p.store.PushToast("已还原 "+pathBase(filePath)+" 的未保存修改", state.ToastInfo, 2*time.Second)
	p.localRev().Bump()
}

func braunPrimaryKeycap(
	pal theme.Palette,
	iconName string,
	text string,
	tooltip string,
	highlighted bool,
	spinning bool,
) ui.Element {
	bg := pal.CardBg
	border := pal.Border
	ink := pal.Muted
	weight := 550
	if highlighted || spinning {
		bg = pal.Orange
		border = pal.Orange
		ink = style.Hex("#FFFFFF")
		weight = 650
	}

	attrs := []style.Attr{
		style.Height(24), style.Padding(0, 8), style.Gap(4),
		style.Align(style.Center), style.Radius(6),
		style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
		style.Cursor(style.CursorPointer), style.NoShrink(true),
	}
	if !highlighted && !spinning {
		attrs = append(attrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
	}
	btn := ui.Row().
		Style(attrs...).
		Role(ui.RoleButton).
		Label(text)

	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	btn.Children(func() {
		if spinning {
			theme.LiveSpinner(pal, 11)
		} else if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(style.FontSize(11.5), style.TextColor(ink))
			}
		}
		ui.Text(text).Style(style.FontSize(11.5), style.FontWeight(style.Weight(weight)), style.TextColor(ink), style.NoWrap(true))
	})
	return btn
}

func (p *Panel) isCodeSaving() bool {
	p.mu.Lock()
	saving := p.codeSaving
	p.mu.Unlock()
	return saving
}

func (p *Panel) canWriteFile() bool {
	return p.writeFileFn != nil || p.canFetch()
}

func (p *Panel) triggerSave(snap panelSnapshot, filePath, curContent string, dirty bool) {
	if !dirty {
		p.store.PushToast("当前文件无未保存修改", state.ToastInfo, 1800*time.Millisecond)
		return
	}
	if !p.canWriteFile() {
		p.store.PushToast("离线模式下无法保存文件", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	p.saveFileContent(snap, filePath, curContent)
}

func (p *Panel) saveFileContent(snap panelSnapshot, filePath, content string) {
	p.saveFileContentWithOptions(snap, filePath, content, false)
}

func (p *Panel) saveFileContentWithOptions(snap panelSnapshot, filePath, content string, forceOverwrite bool) {
	filePath = canonicalSidecarFilePath(snap.workspace, filePath)
	reqID := p.fileSaveSeq.Add(1)
	fullPath := resolveFullPath(snap.workspace, filePath)
	writeFn := p.writeFileFn

	var expectedMtime int64
	var expectedSHA string
	if !forceOverwrite {
		if doc := p.fileDocs[filePath]; doc != nil {
			expectedMtime = doc.origMtimeMs
			expectedSHA = doc.origSHA256
		}
	}

	p.mu.Lock()
	if p.codeSavingPaths == nil {
		p.codeSavingPaths = make(map[string]bool)
	}
	if p.fileSaveSeqByPath == nil {
		p.fileSaveSeqByPath = make(map[string]uint64)
	}
	p.codeSavingPaths[filePath] = true
	p.fileSaveSeqByPath[filePath] = reqID
	p.codeSaving = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		var (
			res writeFileResult
			err error
		)
		if writeFn != nil {
			err = writeFn(ctx, fullPath, content, snap.sessionID, snap.connectionID)
			res = writeFileResult{Path: fullPath, SHA256: sha256HexString(content)}
		} else {
			res, err = p.writeFileWithConflictCheck(ctx, fullPath, content, snap.sessionID, snap.connectionID, expectedMtime, expectedSHA)
		}

		p.mu.Lock()
		isLatestForFile := p.fileSaveSeqByPath[filePath] == reqID
		if isLatestForFile {
			delete(p.codeSavingPaths, filePath)
			p.codeSaving = len(p.codeSavingPaths) > 0
		}
		if err == nil && isLatestForFile {
			if p.pendingSavedDocs == nil {
				p.pendingSavedDocs = make(map[string]savedDocResult)
			}
			p.pendingSavedDocs[filePath] = savedDocResult{
				content: content,
				mtimeMs: res.MtimeMs,
				sha256:  res.SHA256,
			}
			p.codeSavedPath = filePath
			p.codeSavedContent = content
			p.codeHasSavedRes = true
			p.fileContentCache[filePath] = content
			if res.MtimeMs > 0 {
				if p.fileMtimeCache == nil {
					p.fileMtimeCache = make(map[string]int64)
				}
				p.fileMtimeCache[filePath] = res.MtimeMs
			}
			// Invalidate git changes cache so Changes tab picks up the edit.
			p.loadedChangesFor = ""
		}
		p.mu.Unlock()

		if !isLatestForFile {
			return
		}

		var conflictErr *fileSaveConflictError
		if errors.As(err, &conflictErr) {
			p.openSaveConflictModal(snap, filePath, content)
			p.store.PushToast("检测到文件已被外部修改，请确认覆盖或重新加载", state.ToastWarning, 3800*time.Millisecond)
			p.localRev().Notify()
			return
		}

		if err != nil {
			p.store.Update(func(st *state.State) {
				st.Sidecar.Error = "保存文件失败: " + err.Error()
			})
			p.store.PushToast("保存失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.Update(func(st *state.State) {
				if sameNormalizedPath(st.Sidecar.SelectedFilePath, filePath) {
					st.Sidecar.SelectedFileContent = content
				}
				st.Sidecar.Error = ""
			})
			p.store.PushToast("已保存 "+pathBase(filePath), state.ToastSuccess, 2500*time.Millisecond)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) createWorkspaceFile(snap panelSnapshot, fullPath string) {
	fullPath = canonicalSidecarFilePath(snap.workspace, fullPath)
	reqID := p.fileSaveSeq.Add(1)
	writeFn := p.writeFileFn

	p.mu.Lock()
	if p.codeSavingPaths == nil {
		p.codeSavingPaths = make(map[string]bool)
	}
	if p.fileSaveSeqByPath == nil {
		p.fileSaveSeqByPath = make(map[string]uint64)
	}
	p.codeSavingPaths[fullPath] = true
	p.fileSaveSeqByPath[fullPath] = reqID
	p.codeSaving = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		var err error
		if writeFn != nil {
			err = writeFn(ctx, fullPath, "", snap.sessionID, snap.connectionID)
		} else {
			err = p.client.WriteFile(ctx, fullPath, "", snap.sessionID, snap.connectionID)
		}

		p.mu.Lock()
		isLatest := p.fileSaveSeqByPath[fullPath] == reqID
		if isLatest {
			delete(p.codeSavingPaths, fullPath)
			p.codeSaving = len(p.codeSavingPaths) > 0
		}
		if err == nil && isLatest {
			if p.pendingSavedDocs == nil {
				p.pendingSavedDocs = make(map[string]savedDocResult)
			}
			p.pendingSavedDocs[fullPath] = savedDocResult{content: "", sha256: sha256HexString("")}
			p.codeSavedPath = fullPath
			p.codeSavedContent = ""
			p.codeHasSavedRes = true
			p.loadedFilesFor = ""
			p.loadedChangesFor = ""
		}
		p.mu.Unlock()
		if !isLatest {
			return
		}

		if err != nil {
			p.store.Update(func(st *state.State) {
				st.Sidecar.Error = "创建文件失败: " + err.Error()
			})
			p.store.PushToast("创建文件失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.PushToast("已新建文件 "+pathBase(fullPath), state.ToastSuccess, 2500*time.Millisecond)
			if p.canFetch() {
				p.fetchFileTree(snap)
			}
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) flattenTree(entries []api.FileTreeEntry, depth int) []flatTreeRow {
	var out []flatTreeRow
	for _, e := range entries {
		if p.hideHiddenFiles && isHiddenEntryName(e.Name) {
			continue
		}
		out = append(out, flatTreeRow{entry: e, depth: depth})
		if e.IsDir && p.expandedDirs[e.Path] && e.Children != nil {
			out = append(out, p.flattenTree(*e.Children, depth+1)...)
		}
	}
	return out
}

func (p *Panel) buildFilteredRows(
	tree []api.FileTreeEntry,
	remote []api.FileTreeEntry,
	useRemote bool,
	query string,
) []flatTreeRow {
	seen := make(map[string]bool)
	var out []flatTreeRow

	if useRemote && len(remote) > 0 {
		for _, e := range remote {
			if seen[e.Path] || (p.hideHiddenFiles && isHiddenEntryName(e.Name)) {
				continue
			}
			seen[e.Path] = true
			out = append(out, flatTreeRow{entry: e, depth: 0})
		}
	}

	needle := strings.ToLower(query)
	var walk func(items []api.FileTreeEntry)
	walk = func(items []api.FileTreeEntry) {
		for _, e := range items {
			if p.hideHiddenFiles && isHiddenEntryName(e.Name) {
				continue
			}
			hay := strings.ToLower(e.Name + " " + e.Path)
			if strings.Contains(hay, needle) && !seen[e.Path] {
				seen[e.Path] = true
				out = append(out, flatTreeRow{entry: e, depth: 0})
			}
			if e.Children != nil {
				walk(*e.Children)
			}
		}
	}
	walk(tree)
	return out
}

func fileEntryIcon(e api.FileTreeEntry, expanded bool, pal theme.Palette) (string, style.Color) {
	if e.IsDir {
		if expanded {
			return "folder-open", pal.Amber
		}
		return "folder", pal.Amber
	}
	if kind, ok := plugins_host.IsHeavyWebFile(e.Path); ok {
		return plugins_host.KindIconName(kind), pal.Orange
	}
	ext := strings.ToLower(path.Ext(e.Name))
	switch ext {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs",
		".py", ".rs", ".java", ".kt", ".c", ".cc", ".cpp", ".h", ".hpp",
		".json", ".yaml", ".yml", ".toml", ".xml", ".html", ".css", ".scss",
		".sh", ".bash", ".zsh", ".ps1", ".sql", ".proto", ".graphql", ".md", ".mdx":
		return "file-code", pal.Blue
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".svg", ".ico":
		return "image", pal.Violet
	case ".diff", ".patch":
		return "file-diff", pal.Orange
	default:
		return "file", pal.Muted
	}
}

func formatByteSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1fK", float64(n)/1024.0)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/(1024.0*1024.0))
	}
}

func isKnownBinaryFile(filePath string) bool {
	ext := strings.ToLower(pathExt(filePath))
	switch ext {
	case ".exe", ".dll", ".so", ".dylib", ".bin", ".msi", ".dmg", ".pkg",
		".ipa", ".apk", ".aab", ".deb", ".rpm", ".appimage", ".iso",
		".zip", ".tar", ".gz", ".tgz", ".xz", ".bz2", ".7z", ".rar", ".zst",
		".wasm", ".o", ".a", ".lib", ".pdb", ".elf", ".class", ".jar", ".war", ".pyc", ".pyo",
		".ttf", ".otf", ".woff", ".woff2", ".eot", ".ico", ".icns",
		".db", ".sqlite", ".sqlite3":
		return true
	default:
		return false
	}
}

func binaryFileKindLabel(filePath string) string {
	ext := strings.ToLower(pathExt(filePath))
	switch ext {
	case ".exe":
		return "Windows 可执行文件 (.exe)"
	case ".dll":
		return "Windows 动态链接库 (.dll)"
	case ".so", ".dylib":
		return "原生共享库 (" + ext + ")"
	case ".wasm":
		return "WebAssembly 二进制模块 (.wasm)"
	case ".ipa", ".apk", ".aab":
		return "移动应用安装包 (" + ext + ")"
	case ".msi", ".dmg", ".pkg", ".deb", ".rpm":
		return "系统安装包 (" + ext + ")"
	case ".zip", ".tar", ".gz", ".tgz", ".xz", ".bz2", ".7z", ".rar", ".zst":
		return "压缩归档文件 (" + ext + ")"
	case ".db", ".sqlite", ".sqlite3":
		return "SQLite 数据库文件 (" + ext + ")"
	default:
		if ext != "" {
			return "二进制文件 (" + ext + ")"
		}
		return "二进制文件"
	}
}

func (p *Panel) revealInExplorer(snap panelSnapshot, fullPath string) {
	fullPath = strings.TrimSpace(fullPath)
	if fullPath == "" {
		return
	}
	if p.canFetch() {
		go func() {
			ctx, cancel := fetchCtx()
			defer cancel()
			if _, err := p.client.OpenSystemFile(ctx, fullPath, "reveal", snap.sessionID, snap.connectionID); err != nil {
				p.openInDefaultApp(pathDir(fullPath))
			}
		}()
		return
	}
	p.openInDefaultApp(pathDir(fullPath))
}

func looksBinary(s string) bool {
	if s == "" {
		return false
	}
	checkLen := len(s)
	if checkLen > 8192 {
		checkLen = 8192
	}
	return bytes.IndexByte([]byte(s[:checkLen]), 0) >= 0
}

// --- Async API loaders for Files tab ---

func (p *Panel) fetchFileTree(snap panelSnapshot) {
	reqID := p.filesSeq.Add(1)
	hideHidden := p.hideHiddenFiles
	p.setLoading(true, "")
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		tree, err := p.client.GetFileTreeWithOptions(ctx, api.FileTreeOptions{
			Path:         snap.workspace,
			SessionID:    snap.sessionID,
			ConnectionID: snap.connectionID,
			Depth:        6,
			HideHidden:   hideHidden,
		})
		if p.filesSeq.Load() != reqID {
			return
		}
		p.store.Update(func(st *state.State) {
			if st.ActiveSessionKey != snap.sessionKey {
				return
			}
			st.Sidecar.Loading = false
			if err != nil {
				st.Sidecar.Error = "加载文件树失败: " + err.Error()
				return
			}
			st.Sidecar.FileTree = tree
			st.Sidecar.Error = ""
		})
		p.localRev().Notify()
	}()
}

func (p *Panel) fetchSubdir(snap panelSnapshot, dirPath string) {
	treeEpoch := p.filesSeq.Load()
	hideHidden := p.hideHiddenFiles
	p.mu.Lock()
	if p.dirLoading[dirPath] {
		p.mu.Unlock()
		return
	}
	p.dirLoading[dirPath] = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		tree, err := p.client.GetFileTreeWithOptions(ctx, api.FileTreeOptions{
			Path:         dirPath,
			SessionID:    snap.sessionID,
			ConnectionID: snap.connectionID,
			Depth:        2,
			HideHidden:   hideHidden,
		})
		p.mu.Lock()
		delete(p.dirLoading, dirPath)
		sameWorkspace := p.lastWorkspace == "" || p.lastWorkspace == snap.workspace
		p.mu.Unlock()
		if p.filesSeq.Load() != treeEpoch || !sameWorkspace {
			p.localRev().Notify()
			return
		}
		p.store.Update(func(st *state.State) {
			if st.ActiveSessionKey != snap.sessionKey {
				return
			}
			if err != nil {
				st.Sidecar.Error = "展开目录失败: " + err.Error()
				return
			}
			children := cloneFileTreeEntries(tree.Items)
			st.Sidecar.FileTree.Items = attachDirChildren(st.Sidecar.FileTree.Items, dirPath, children)
		})
		p.localRev().Notify()
	}()
}

func cloneFileTreeEntries(items []api.FileTreeEntry) []api.FileTreeEntry {
	if len(items) == 0 {
		return nil
	}
	out := make([]api.FileTreeEntry, len(items))
	for i, it := range items {
		out[i] = it
		if it.Children != nil {
			cp := cloneFileTreeEntries(*it.Children)
			out[i].Children = &cp
		}
	}
	return out
}

func attachDirChildren(items []api.FileTreeEntry, targetPath string, children []api.FileTreeEntry) []api.FileTreeEntry {
	if len(items) == 0 {
		return nil
	}
	out := make([]api.FileTreeEntry, len(items))
	for i, it := range items {
		out[i] = it
		if it.Path == targetPath {
			cp := cloneFileTreeEntries(children)
			out[i].Children = &cp
		} else if it.Children != nil {
			cp := attachDirChildren(*it.Children, targetPath, children)
			out[i].Children = &cp
		}
	}
	return out
}

func (p *Panel) fetchFileContent(snap panelSnapshot, filePath string) {
	filePath = canonicalSidecarFilePath(snap.workspace, filePath)
	reqID := p.fileReadSeq.Add(1)
	p.mu.Lock()
	p.fileLoading = true
	p.fileLoadingMap[filePath] = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		fullPath := resolveFullPath(snap.workspace, filePath)
		content, mtimeMs, err := p.readFileWithMeta(ctx, fullPath, snap.sessionID, snap.connectionID)
		p.mu.Lock()
		delete(p.fileLoadingMap, filePath)
		if p.fileReadSeq.Load() == reqID {
			p.fileLoading = false
		}
		if err == nil {
			p.fileContentCache[filePath] = content
			if mtimeMs > 0 {
				if p.fileMtimeCache == nil {
					p.fileMtimeCache = make(map[string]int64)
				}
				p.fileMtimeCache[filePath] = mtimeMs
			}
		}
		p.mu.Unlock()
		p.store.Update(func(st *state.State) {
			if st.ActiveSessionKey != snap.sessionKey {
				return
			}
			if err != nil {
				st.Sidecar.Error = "读取文件失败: " + err.Error()
				return
			}
			if sameNormalizedPath(st.Sidecar.SelectedFilePath, filePath) {
				st.Sidecar.SelectedFileContent = content
				st.Sidecar.Error = ""
			}
		})
		p.localRev().Notify()
	}()
}

func (p *Panel) fetchSearchFiles(snap panelSnapshot, query string) {
	reqID := p.searchSeq.Add(1)
	p.mu.Lock()
	p.searchLoading = true
	p.searchQuerySent = query
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		items, err := p.client.SearchFiles(ctx, query, snap.sessionID, snap.connectionID, 40)
		if p.searchSeq.Load() != reqID {
			return
		}
		p.mu.Lock()
		p.searchLoading = false
		if err == nil {
			p.searchResults = items
			p.searchActive = true
		}
		p.mu.Unlock()
		p.localRev().Notify()
	}()
}
