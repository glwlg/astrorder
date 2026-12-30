package sidecar

import (
	"bytes"
	"fmt"
	"path"
	"strings"
	"time"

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

type openFileDoc struct {
	path              string
	origContent       string
	lastStoreContent  string
	binary            bool
	editorState       *editor.State
	mdMode            string // "preview" (default for .md) | "split" | "source"
	tocOpen           bool
	activeHeadingIdx  int
	previewScroll     ui.ScrollState
	forceReload       bool
	appliedLineSeq    uint64
	langOverride      string
	findOpen          bool
	findReplaceOpen   bool
	findQuery         string
	findReplaceText   string
	findCaseSensitive bool
	findMatchIdx      int
	findLastQuery     string
	findLastCase      bool
	findLastVersion   uint64
	findMatches       []textMatchRange
	gotoLineOpen      bool
	gotoLineInput     string
}

func (d *openFileDoc) isDirty() bool {
	if d == nil || d.binary || d.editorState == nil || d.editorState.Buffer == nil {
		return false
	}
	return bufferContent(d.editorState.Buffer) != d.origContent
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
	delete(p.imageStageHandles, filePath)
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
	return bufferContent(p.codeState.Buffer) != p.codeOrigContent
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
		return
	}
	if p == nil || p.codeBinary || p.codeState == nil || p.codeState.Buffer == nil {
		return
	}
	p.codeState.Buffer.Set(text)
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

func (p *Panel) renderFilesTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	// 1. Workspace Breadcrumb & Action Toolbar (New File / New Folder / Upload / Expand-Collapse / Hide Hidden / Reveal Root / Refresh).
	p.renderFileExplorerHeader(c, pal, snap, svc)
	// 2. Search Bar + Filename/Content Mode Toggle (1:1 FileTreeViewer.tsx + content search).
	p.renderFileSearchBar(c, pal, snap, svc)
	if p.newFileOpen {
		p.renderNewFileBar(c, pal, snap, svc)
	}

	// Trigger remote filename search or workspace content search when query or mode changes.
	mode := p.effectiveFileSearchMode()
	queryKey := mode + "\x00" + p.fileQuery
	if queryKey != p.lastFileQuery {
		p.lastFileQuery = queryKey
		trimmed := strings.TrimSpace(p.fileQuery)
		if trimmed == "" {
			p.mu.Lock()
			p.searchActive = false
			p.searchResults = nil
			p.searchQuerySent = ""
			p.searchLoading = false
			p.contentSearchLoading = false
			p.contentSearchQuery = ""
			p.contentSearchResults = nil
			p.mu.Unlock()
		} else if mode == "content" {
			p.runContentSearch(snap, trimmed, svc)
		} else if p.canFetch() {
			p.fetchSearchFiles(snap, trimmed, svc)
		}
	}

	// Ctrl+C copies currently selected tree file to system clipboard (1:1 FileTreeViewer.tsx).
	if p.selectedTreePath != "" && c.Shortcut(ui.Cmd, ui.KeyC) && !c.ShortcutRepeated() {
		p.stageCopyFilesToClipboard(snap, []string{resolveFullPath(snap.workspace, p.selectedTreePath)}, svc)
	}

	// File tree occupies 100% height inside the File Tree tab and supports OS drag-and-drop file upload.
	pane := ui.Column(c).
		Key("sidecar-file-tree-pane").
		FillWidth().
		Grow(1).
		MinHeight(0)

	draggingFiles := pane.FileDragOver()
	if dropped := pane.DroppedFiles(); len(dropped) > 0 {
		p.uploadDroppedLocalPaths(snap, p.defaultParentDir(snap), dropped, svc)
	}

	pane.Children(func() {
		trimmed := strings.TrimSpace(p.fileQuery)
		if mode == "content" && trimmed != "" {
			p.renderContentSearchResults(c, pal, trimmed)
		} else {
			p.renderFileTree(c, pal, snap, svc)
		}

		if draggingFiles {
			ui.Column(c).
				Key("sidecar-file-drop-overlay").
				Absolute().
				Fill().
				Padding(10).
				Children(func() {
					ui.Column(c).
						Grow(1).
						FillWidth().
						Center().
						Gap(8).
						Radius(10).
						Background(pal.BlueSoft).
						Border(2, pal.Blue).
						Children(func() {
							if svg := theme.Icon("arrow-down"); svg != nil {
								ui.Icon(c, svg).FontSize(22).TextColor(pal.Blue).Rotate(180)
							}
							ui.Text(c, "松开鼠标上传文件到当前目录").
								FontSize(13).
								FontWeight(650).
								TextColor(pal.Blue)
						})
				})
		}
	})
}

func (p *Panel) renderFileSearchBar(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	placeholder := "筛选或搜索工作区文件..."
	if p.effectiveFileSearchMode() == "content" {
		placeholder = "搜索工作区文本内容并跳转到行..."
	}
	ui.Row(c).
		Key("sidecar-file-search-bar").
		FillWidth().
		Padding(6, 10).
		Gap(6).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			ui.Row(c).
				Grow(1).
				MinWidth(0).
				Height(28).
				Padding(0, 8).
				Gap(6).
				AlignItems(ui.Center).
				Radius(8).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Children(func() {
					if svg := theme.Icon("search"); svg != nil {
						ui.Icon(c, svg).FontSize(13).TextColor(pal.Subtle)
					}
					ui.TextInputBase(c, &p.fileQuery).
						Grow(1).
						FontSize(12.5).
						TextColor(pal.Ink).
						Placeholder(placeholder).
						PlaceholderColor(pal.Subtle).
						Label("搜索文件")
					if p.fileQuery != "" {
						clearBtn := ui.Box(c).
							Size(18, 18).
							Center().
							Radius(4).
							Cursor(ui.CursorPointer).
							Label("清除搜索").
							Children(func() {
								if svg := theme.Icon("x"); svg != nil {
									ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
								}
							})
						if clearBtn.Clicked() {
							p.fileQuery = ""
						}
					}
				})

			p.renderFileSearchModeToggle(c, pal)
		})
}

func (p *Panel) renderNewFileBar(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	submitNewFile := func() {
		rel := strings.TrimSpace(strings.ReplaceAll(p.newFilePath, `\`, "/"))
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
		p.newFileOpen = false
		p.newFilePath = ""
		p.codeForceReload = true
		p.mu.Lock()
		p.fileContentCache[fullPath] = ""
		p.fileRequested[fullPath] = true
		p.mu.Unlock()
		if doc := p.fileDocs[fullPath]; doc != nil {
			doc.mdMode = "source"
			doc.forceReload = true
		} else {
			p.fileDocs[fullPath] = &openFileDoc{
				path:    fullPath,
				mdMode:  "source",
				tocOpen: true,
			}
		}
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = fullPath
			st.Sidecar.SelectedFileContent = ""
			st.Sidecar.Error = ""
		})
		p.OpenTab(SidecarFileTab(fullPath))
		if p.canWriteFile() {
			p.createWorkspaceFile(snap, fullPath, svc)
		} else {
			p.store.PushToast("已创建本地草稿: "+pathBase(fullPath), state.ToastInfo, 2500*time.Millisecond)
		}
	}

	ui.Row(c).
		Key("sidecar-new-file-bar").
		FillWidth().
		Padding(6, 10).
		Gap(6).
		AlignItems(ui.Center).
		Background(pal.WellBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			ui.Row(c).
				Grow(1).
				MinWidth(0).
				Height(28).
				Padding(0, 8).
				Gap(5).
				AlignItems(ui.Center).
				Radius(7).
				Background(pal.CardBg).
				Border(1, pal.Orange.Alpha(0.55)).
				Children(func() {
					if svg := theme.Icon("file-code"); svg != nil {
						ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Orange)
					}
					inp := ui.TextInputBase(c, &p.newFilePath).
						Grow(1).
						Font("monospace").
						FontSize(12).
						TextColor(pal.Ink).
						Placeholder("相对路径，如 notes/plan.md").
						PlaceholderColor(pal.Subtle).
						Label("新建文件路径")
					if inp.Submitted() {
						submitNewFile()
					}
				})

			createBtn := braunPrimaryKeycap(c, pal, "plus", "创建", "创建并打开新文件", true, false)
			if createBtn.Clicked() {
				submitNewFile()
			}

			cancelBtn := compactKeycap(c, pal, "", "取消", "取消新建文件", false)
			if cancelBtn.Clicked() {
				p.newFileOpen = false
				p.newFilePath = ""
			}
		})
}

func (p *Panel) renderFileTree(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	query := strings.TrimSpace(p.fileQuery)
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
		ui.Column(c).Grow(1).FillWidth().Center().Padding(20, 16).Gap(8).Children(func() {
			if snap.sidecar.Loading || searchLoading {
				theme.LiveSpinner(c, pal, 20)
				ui.Text(c, "正在加载工作区文件...").FontSize(12.5).TextColor(pal.Muted)
				return
			}
			if snap.sidecar.Error != "" && query == "" {
				if svg := theme.Icon("alert-triangle"); svg != nil {
					ui.Icon(c, svg).FontSize(22).TextColor(pal.Red)
				}
				ui.Text(c, snap.sidecar.Error).FontSize(12).TextColor(pal.Muted).Wrap()
				retryBtn := compactKeycap(c, pal, "refresh", "重试加载", "重新加载工作区文件树", true)
				if retryBtn.Clicked() && p.canFetch() {
					p.fetchFileTree(snap, svc)
				}
				return
			}
			if svg := theme.Icon("folder"); svg != nil {
				ui.Icon(c, svg).FontSize(22).TextColor(pal.Subtle)
			}
			msg := "暂无工作区文件"
			if query != "" {
				msg = fmt.Sprintf("未找到匹配 “%s” 的文件", query)
			}
			ui.Text(c, msg).FontSize(12.5).TextColor(pal.Muted)
			if query == "" {
				ui.Row(c).Gap(6).PaddingTop(4).AlignItems(ui.Center).Children(func() {
					nf := compactKeycap(c, pal, "plus", "新建文件", "在当前目录新建文件", false)
					if nf.Clicked() {
						p.openNewFileModal(snap, p.defaultParentDir(snap))
					}
					nd := compactKeycap(c, pal, "folder", "新建文件夹", "在当前目录新建文件夹", false)
					if nd.Clicked() {
						p.openNewFolderModal(snap, p.defaultParentDir(snap))
					}
				})
			}
		})
		return
	}

	gitMap := buildGitStatusMap(snap)
	seenFileMenu := false
	ui.Scroll(c).Key("sidecar-file-tree-scroll").Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 6).Gap(1).Children(func() {
			for _, r := range rows {
				p.renderFileTreeRow(c, pal, snap, r, query != "", dirLoading[r.entry.Path], gitMap, svc, &seenFileMenu)
			}
		})
	})
	if !seenFileMenu {
		p.openFileTreeMenuPath = ""
	}
}

func (p *Panel) renderFileTreeRow(
	c *ui.Context,
	pal theme.Palette,
	snap panelSnapshot,
	row flatTreeRow,
	showRelPath bool,
	isLoadingDir bool,
	gitMap map[string]string,
	svc ui.Services,
	seenFileMenu *bool,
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

	rowMenu := func(m *ui.Menu) {
		p.selectedTreePath = entry.Path
		p.buildFileEntryMenu(m, snap, entry, expanded, svc)
	}

	indent := float32(8 + row.depth*14)
	rowEl := ui.Row(c).
		Key("ftree-"+entry.Path).
		FillWidth().
		Height(28).
		Padding(0, 6, 0, indent).
		Gap(6).
		AlignItems(ui.Center).
		Radius(6).
		Cursor(ui.CursorPointer).
		Label(entry.Name).
		PopoverMenu(rowMenu, sidecarPopoverMenuOptions(pal))

	menuOpen := p.openFileTreeMenuPath != "" && p.openFileTreeMenuPath == entry.Path
	hovered := rowEl.Hovered()
	showActions := hovered || menuOpen
	if selected {
		rowEl.Background(pal.SelectedBg)
	} else if showActions {
		rowEl.Background(pal.CardHover)
	}

	actionConsumed := false
	rowEl.Children(func() {
		// Left Braun orange indicator on selected item.
		if selected {
			ui.Box(c).Size(2.5, 14).Radius(2).Background(pal.Orange).Shrink(0)
		}

		// Folder chevron or spacer.
		if entry.IsDir {
			chevName := "chevron-right"
			if expanded {
				chevName = "chevron-down"
			}
			if svg := theme.Icon(chevName); svg != nil {
				ui.Icon(c, svg).FontSize(11).TextColor(pal.Subtle)
			}
		} else {
			ui.Box(c).Width(11).Shrink(0)
		}

		// File / folder crisp SVG icon.
		iconName, iconCol := fileEntryIcon(entry, expanded, pal)
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(c, svg).FontSize(14).TextColor(iconCol)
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
		ui.Text(c, entry.Name).
			FontSize(12.5).
			FontWeight(nameWeight).
			TextColor(nameCol).
			NoWrap().
			Ellipsis("…").
			Shrink(1)

		if showRelPath {
			if dir := pathDir(displayRelPath(snap.workspace, entry.Path)); dir != "" {
				ui.Text(c, dir).
					FontSize(11).
					TextColor(pal.Subtle).
					NoWrap().
					TruncateStart().
					Grow(1)
			}
		} else {
			ui.Box(c).Grow(1)
		}

		// Git status badge (M / A / D / U / R)
		if gitStatus != "" && !showActions {
			lbl, fg, bg := gitStatusBadgeStyle(gitStatus, pal)
			ui.Box(c).
				Padding(0.5, 4).
				Radius(4).
				Background(bg).
				Shrink(0).
				Children(func() {
					ui.Text(c, lbl).Font("monospace").FontSize(9.5).FontWeight(700).TextColor(fg).NoWrap()
				})
		}

		if showActions {
			// Subtle inline hover actions: Quote/NewFile + "..." context menu button
			if entry.IsDir {
				addBtn := ui.ButtonBase(c).
					Key("ftree-add-"+entry.Path).
					Size(20, 20).
					Radius(4).
					Center().
					Cursor(ui.CursorPointer).
					Label("新建于·" + entry.Name).
					Tooltip("在此目录新建文件").
					Shrink(0)
				if addBtn.Hovered() {
					addBtn.Background(pal.SelectedBg)
				}
				addBtn.Children(func() {
					if svg := theme.Icon("plus"); svg != nil {
						ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
					}
				})
				if addBtn.Clicked() {
					actionConsumed = true
					p.selectedTreePath = entry.Path
					p.openNewFileModal(snap, resolveFullPath(snap.workspace, entry.Path))
				}
			} else {
				qBtn := ui.ButtonBase(c).
					Key("ftree-quote-"+entry.Path).
					Size(20, 20).
					Radius(4).
					Center().
					Cursor(ui.CursorPointer).
					Label("引用·" + entry.Name).
					Tooltip("引用到对话输入框").
					Shrink(0)
				if qBtn.Hovered() {
					qBtn.Background(pal.SelectedBg)
				}
				qBtn.Children(func() {
					if svg := theme.Icon("at-sign"); svg != nil {
						ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
					}
				})
				if qBtn.Clicked() {
					actionConsumed = true
					p.selectedTreePath = entry.Path
					p.quoteFilePathToComposer(snap, resolveFullPath(snap.workspace, entry.Path))
				}
			}

			moreBtn := ui.ButtonBase(c).
				Key("ftree-more-"+entry.Path).
				Size(20, 20).
				Radius(4).
				Center().
				Cursor(ui.CursorPointer).
				Label("操作·" + entry.Name).
				Tooltip("更多操作").
				Shrink(0)
			if moreBtn.Hovered() || menuOpen {
				moreBtn.Background(pal.SelectedBg)
			}
			moreBtn.Children(func() {
				if svg := theme.Icon("more-horizontal"); svg != nil {
					ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Muted)
				}
			})
			btnOpen := menuOpen
			btnOpts := sidecarPopoverMenuButtonOptions(pal)
			btnOpts.Open = &btnOpen
			moreBtn.PopoverMenuButton(rowMenu, btnOpts)
			if btnOpen {
				p.openFileTreeMenuPath = entry.Path
				if seenFileMenu != nil {
					*seenFileMenu = true
				}
			} else if p.openFileTreeMenuPath == entry.Path {
				p.openFileTreeMenuPath = ""
			}
			if moreBtn.Clicked() || btnOpen {
				actionConsumed = true
			}
		} else if isLoadingDir {
			theme.LiveSpinner(c, pal, 12)
		} else if !entry.IsDir && entry.Size > 0 {
			ui.Text(c, formatByteSize(entry.Size)).
				Font("monospace").
				FontSize(10.5).
				TextColor(pal.Subtle).
				NoWrap().
				Shrink(0)
		}
	})

	if rowEl.RightClicked() {
		p.selectedTreePath = entry.Path
	}

	if !actionConsumed && rowEl.Clicked() {
		p.selectedTreePath = entry.Path
		if entry.IsDir {
			nextExpanded := !expanded
			p.expandedDirs[entry.Path] = nextExpanded
			if nextExpanded && entry.Children == nil && p.canFetch() {
				p.fetchSubdir(snap, entry.Path, svc)
			}
		} else {
			p.selectFile(snap, entry.Path, svc)
		}
	}
}

func (p *Panel) selectFile(snap panelSnapshot, filePath string, svc ui.Services) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	if spec, ok := plugins_host.ViewerSpecForFile(filePath, fullPath, snap.sessionID, snap.connectionID); ok {
		p.setPreviewSpec(spec)
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = filePath
		})
		p.OpenTab(state.SidecarPreview)
		// Keep raw text warm for text-based heavy formats if the user returns to 文件.
		if p.canFetch() && isTextInspectableHeavyKind(spec.Kind) {
			p.fetchFileContent(snap, filePath, svc)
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
			p.fetchImageFile(snap, filePath, svc)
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
		p.fetchFileContent(snap, filePath, svc)
	}
}

// renderFileViewerTab renders an independent full-height file tab ("file:<path>")
// matching real Astrorder's MonacoViewer.tsx 1:1:
//   - Single sleek 40px header: filename + dirty dot + locate-in-tree + Markdown mode toggle (阅读 | 源码) + 保存/还原 + 刷新 + 打开 + 复制路径
//   - Markdown files (.md/.markdown) default to Reading View with left collapsible 目录 (TOC outline)
//   - Code files & Markdown Source mode render the full-height editable ui/editor with syntax highlighting & Ctrl+S save.
func (p *Panel) renderFileViewerTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, filePath string, svc ui.Services) {
	if isImageFile(filePath) {
		p.renderImageViewerTab(c, pal, snap, filePath, svc)
		return
	}
	if isNativeSheetFile(filePath) && !p.isSheetWebViewForced(filePath) {
		p.renderNativeSheetViewer(c, pal, snap, filePath, svc)
		return
	}
	fullPath := resolveFullPath(snap.workspace, filePath)

	// Resolve file content from per-file cache or seeded store fallback.
	p.mu.Lock()
	content, hasCached := p.fileContentCache[filePath]
	fileLoading := p.fileLoadingMap[filePath] || (p.fileLoading && snap.sidecar.SelectedFilePath == filePath)
	codeSaving := p.codeSaving
	var savedApplied bool
	var savedBaseline string
	if p.codeHasSavedRes && p.codeSavedPath == filePath {
		savedApplied = true
		savedBaseline = p.codeSavedContent
		p.codeHasSavedRes = false
	}
	p.mu.Unlock()

	if !hasCached && !isKnownBinaryFile(filePath) && snap.sidecar.SelectedFilePath == filePath {
		content = snap.sidecar.SelectedFileContent
	}

	// Ensure per-file document state exists (Markdown defaults to "preview" Reading Mode with TOC open!).
	doc := p.fileDocs[filePath]
	if doc == nil {
		defaultMode := "source"
		if isMarkdownFile(filePath) {
			defaultMode = "preview"
		}
		doc = &openFileDoc{
			path:    filePath,
			mdMode:  defaultMode,
			tocOpen: true,
		}
		p.fileDocs[filePath] = doc
	}

	if savedApplied {
		doc.origContent = savedBaseline
		doc.lastStoreContent = savedBaseline
		if doc.editorState != nil {
			doc.editorState.DiffBase = editor.NewBuffer(savedBaseline)
			if doc.editorState.Buffer != nil && bufferContent(doc.editorState.Buffer) == savedBaseline {
				doc.editorState.Buffer.MarkSaved()
			}
		}
	}

	// Sync editable editor state for this file tab.
	p.syncFileDocEditor(c, pal, doc, filePath, content)

	// Apply any pending exact line jump queued via OpenFile("file.go#L42") / OpenFileAtLine.
	if jump, hasJump := p.pendingLineJumpFor(filePath); hasJump && jump.line > 0 && jump.seq != doc.appliedLineSeq {
		if !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil && (content != "" || !fileLoading) {
			if isMarkdownFile(filePath) {
				doc.mdMode = "source"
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
			doc.appliedLineSeq = jump.seq
		}
	}

	// Keep legacy single-file pointers in sync with the active file tab for external inspection helpers.
	p.codePath = doc.path
	p.codeOrigContent = doc.origContent
	p.codeLastStoreContent = doc.lastStoreContent
	p.codeBinary = doc.binary
	p.codeState = doc.editorState

	curContent := content
	dirty := false
	langName := "Plain Text"
	lineCount := 0
	cursorLine := 1
	cursorCol := 1
	if !doc.binary && doc.editorState != nil && doc.editorState.Buffer != nil {
		curContent = bufferContent(doc.editorState.Buffer)
		dirty = curContent != doc.origContent
		lineCount = doc.editorState.Buffer.LineCount()
		pos := doc.editorState.CursorPos()
		cursorLine = pos.Line + 1
		cursorCol = pos.Col + 1
		if l := doc.editorState.Buffer.Language(); l != nil && l.Name != "" {
			langName = l.Name
		}
	}

	// Intercept Cmd/Ctrl+S, Cmd/Ctrl+F, Cmd/Ctrl+G, Esc, and font zoom inside the file tab.
	saveShortcut := p.codeSaveShortcut.Swap(false) || (!doc.binary && c.Shortcut(ui.Cmd, ui.KeyS) && !c.ShortcutRepeated())
	if saveShortcut && !codeSaving {
		p.triggerSave(snap, filePath, curContent, dirty, svc)
		codeSaving = p.isCodeSaving()
	}
	if p.codeFindShortcut.Swap(false) || (!doc.binary && c.Shortcut(ui.Cmd, ui.KeyF) && !c.ShortcutRepeated()) {
		doc.findOpen = true
	}
	if p.codeGotoShortcut.Swap(false) || (!doc.binary && c.Shortcut(ui.Cmd, ui.KeyG) && !c.ShortcutRepeated()) {
		doc.gotoLineOpen = !doc.gotoLineOpen
	}
	if !doc.binary && c.Shortcut(0, ui.KeyEscape) && !c.ShortcutRepeated() {
		if doc.findOpen {
			doc.findOpen = false
			doc.findReplaceOpen = false
			p.syncDocFindMatches(pal, doc, curContent, false)
		}
		if doc.gotoLineOpen {
			doc.gotoLineOpen = false
		}
	}
	if !doc.binary && c.Shortcut(ui.Cmd, ui.KeyEqual) && !c.ShortcutRepeated() {
		p.adjustCodeFontSize(1.0)
	} else if !doc.binary && c.Shortcut(ui.Cmd, ui.KeyMinus) && !c.ShortcutRepeated() {
		p.adjustCodeFontSize(-1.0)
	}

	heavySpec, isHeavy := plugins_host.ViewerSpecForFile(filePath, fullPath, snap.sessionID, snap.connectionID)
	isMD := !doc.binary && isMarkdownFile(filePath)
	isReadingMode := isMD && doc.mdMode == "preview"
	isSplitMode := isMD && doc.mdMode == "split"

	// Attach custom Braun context menu items to the code editor.
	if !doc.binary && doc.editorState != nil {
		p.attachEditorContextMenu(snap, doc, filePath, fullPath, langName, svc)
	}

	ui.Column(c).
		Key("sidecar-file-viewer-" + filePath).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Background(pal.CardBg).
		Children(func() {
			// Single crisp 40px File Header Toolbar matching real Astrorder MonacoViewer.tsx
			ui.Row(c).
				Key("sidecar-code-toolbar").
				Height(40).
				FillWidth().
				Padding(0, 8).
				Gap(4).
				AlignItems(ui.Center).
				Background(pal.CardBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					ui.Text(c, pathBase(filePath)).
						FontSize(12.5).
						FontWeight(620).
						TextColor(pal.Ink).
						NoWrap().
						Ellipsis("…").
						Shrink(1).
						MinWidth(32).
						Tooltip(fullPath)

					if !doc.binary && !isMD {
						p.renderLanguageSelectorPill(c, pal, doc, langName)
					}

					if dirty {
						ui.Box(c).
							Key("sidecar-code-dirty-badge").
							Padding(1.5, 5).
							Radius(99).
							Background(pal.OrangeSoft).
							Border(1, pal.Orange.Alpha(0.45)).
							Shrink(0).
							Children(func() {
								ui.Text(c, "● 未保存").
									FontSize(10).
									FontWeight(700).
									TextColor(pal.Orange).
									NoWrap()
							})
					}

					ui.Box(c).Grow(1).MinWidth(2)

					// Locate in File Tree icon button (expands ancestor directories automatically)
					locateBtn := iconKeycapSized(c, pal, "folder", "在文件树中定位", "在文件树中定位", false, 24)
					if locateBtn.Clicked() {
						p.revealFileInTree(snap, filePath)
					}

					// Markdown Reading / Split / Source segmented switcher
					if isMD {
						ui.Row(c).
							Key("sidecar-md-mode-seg").
							Padding(2, 2).
							Gap(2).
							Radius(7).
							Background(pal.WellBg).
							Border(1, pal.Border).
							AlignItems(ui.Center).
							Shrink(0).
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
									active := doc.mdMode == opt.val || (opt.val == "preview" && doc.mdMode == "")
									mBtn := ui.ButtonBase(c).
										Key("sidecar-md-mode-"+opt.val).
										Height(22).
										Padding(0, 7).
										Radius(5).
										AlignItems(ui.Center).
										Justify(ui.Center).
										Cursor(ui.CursorPointer).
										Label(opt.label).
										Tooltip(opt.tip).
										Checked(active).
										Shrink(0)
									txtCol := pal.Muted
									w := 500
									if active {
										mBtn.Background(pal.CardBg).Border(1, pal.BorderStrong)
										txtCol = pal.Ink
										w = 620
									} else if mBtn.Hovered() {
										mBtn.Background(pal.CardHover)
										txtCol = pal.Ink
									}
									mBtn.Children(func() {
										ui.Text(c, opt.label).FontSize(11.5).FontWeight(w).TextColor(txtCol).NoWrap()
									})
									if mBtn.Clicked() {
										doc.mdMode = opt.val
									}
								}
							})
					} else if isHeavy {
						prevBtn := compactKeycap(c, pal, "eye", "打开预览", "在重型预览标签页中打开 ("+plugins_host.KindDisplayLabel(heavySpec.Kind)+")", true)
						if prevBtn.Clicked() {
							p.setPreviewSpec(heavySpec)
							p.OpenTab(state.SidecarPreview)
						}
					} else if !doc.binary && (isMermaidFile(filePath) || isSVGFile(filePath)) {
						diagBtn := compactKeycap(c, pal, "eye", "图表预览", "打开 Mermaid / SVG 可视化预览", true)
						if diagBtn.Clicked() {
							p.openRichDiagramPreview(snap, filePath, curContent, svc)
						}
					} else if !doc.binary && isSQLFile(filePath) && p.store.IsPluginEnabled("dbx-viewer") {
						dbxBtn := compactKeycap(c, pal, "database", "在 DBX 打开", "在右侧 DBX 数据库工作台打开此 SQL 文件", false)
						if dbxBtn.Clicked() {
							p.OpenDBXWithSQL(pathBase(filePath), curContent)
						}
					}

					// In-file Find button (Ctrl+F)
					if !doc.binary {
						findBtn := iconKeycapSized(c, pal, "search", "查找", "在当前文件中查找 (Ctrl+F)", doc.findOpen, 24)
						if findBtn.Clicked() {
							doc.findOpen = !doc.findOpen
							if !doc.findOpen {
								doc.findReplaceOpen = false
								p.syncDocFindMatches(pal, doc, curContent, isReadingMode)
							}
						}
					}

					// Quote selection or current file to Chat Composer
					quoteBtn := iconKeycapSized(c, pal, "at-sign", "引用到对话", "将选中片段或当前文件引用到对话输入框", false, 24)
					if quoteBtn.Clicked() {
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
					}

					// Save & Revert buttons
					if !doc.binary {
						saveLabel := "保存"
						if codeSaving {
							saveLabel = "保存中…"
						}
						saveBtn := braunPrimaryKeycap(c, pal, "check", saveLabel, "保存文件修改 (Ctrl+S)", dirty, codeSaving)
						if saveBtn.Clicked() && !codeSaving {
							p.triggerSave(snap, filePath, curContent, dirty, svc)
						}
						if dirty {
							revertBtn := compactKeycap(c, pal, "refresh", "还原", "放弃未保存修改并还原到上次保存内容", false)
							if revertBtn.Clicked() && !codeSaving {
								p.revertFileDoc(doc, filePath, svc)
							}
						}
					}

					// Soft-wrap toggle in code / source / split mode
					if !doc.binary && !isReadingMode {
						wrapBtn := compactKeycap(c, pal, "", "换行", "切换自动换行", p.codeWrap)
						if wrapBtn.Clicked() {
							p.codeWrap = !p.codeWrap
						}
					}

					// Reload file (hidden for known binary files that are never fetched as text)
					if !isKnownBinaryFile(filePath) {
						reloadBtn := iconKeycapSized(c, pal, "refresh", "重新加载", "重新读取文件内容", false, 24)
						if reloadBtn.Clicked() && p.canFetch() {
							doc.forceReload = true
							p.fetchFileContent(snap, filePath, svc)
						}
					}

					// Copy path
					copyBtn := iconKeycapSized(c, pal, "copy", "复制路径", "复制文件完整路径", false, 24)
					if copyBtn.Clicked() {
						svc.WriteClipboard(fullPath)
						p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
					}

					// Open in OS default application
					openBtn := iconKeycapSized(c, pal, "external-link", "打开", "使用系统默认程序打开", false, 24)
					if openBtn.Clicked() {
						p.openInDefaultAppForSnap(snap, fullPath)
					}

					// Overflow menu: Copy Full Content, Download/Save As, Line Numbers, Font Size, Go To Line, Attach
					p.renderFileMoreMenu(c, pal, snap, doc, filePath, fullPath, curContent, isReadingMode, isHeavy, heavySpec, svc)
				})

			// Optional inline Find & Replace / Go-to-Line bars
			if !doc.binary {
				p.renderFileFindBar(c, pal, doc, curContent, isReadingMode, isMD)
				if !isReadingMode {
					p.renderGoToLineBar(c, pal, doc, lineCount)
				}
			}

			// Full-height Body: loading / binary / Markdown Reading (+ TOC) / Markdown Split / editable ui/editor
			switch {
			case fileLoading && curContent == "" && !dirty:
				ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Children(func() {
					theme.LiveSpinner(c, pal, 20)
					ui.Text(c, "正在读取文件内容...").FontSize(12.5).TextColor(pal.Muted)
				})
			case doc.binary:
				kindLabel := binaryFileKindLabel(filePath)
				ui.Column(c).Grow(1).FillWidth().Center().Padding(28, 20).Gap(10).Children(func() {
					ui.Box(c).
						Size(46, 46).
						Radius(12).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Center().
						Children(func() {
							if svg := theme.Icon("package"); svg != nil {
								ui.Icon(c, svg).FontSize(22).TextColor(pal.Muted)
							}
						})
					ui.Text(c, pathBase(filePath)).FontSize(14).FontWeight(650).TextColor(pal.Ink).SingleLine().Ellipsis("…")
					ui.Box(c).Padding(2, 8).Radius(99).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
						ui.Text(c, kindLabel).Font("monospace").FontSize(11).FontWeight(600).TextColor(pal.Muted).SingleLine()
					})
					ui.Text(c, "二进制文件，无法以文本预览").FontSize(12.5).TextColor(pal.Muted)
					ui.Box(c).
						MaxWidth(460).
						Padding(6, 10).
						Radius(8).
						Background(pal.CodeBg).
						Border(1, pal.Border).
						Children(func() {
							ui.Text(c, fullPath).Font("monospace").FontSize(11).TextColor(pal.Subtle).Wrap()
						})
					ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingTop(4).Wrap().Children(func() {
						openDefBtn := compactKeycap(c, pal, "external-link", "默认应用打开", "使用系统默认程序打开该文件", true)
						if openDefBtn.Clicked() {
							p.openInDefaultAppForSnap(snap, fullPath)
						}
						revealBtn := compactKeycap(c, pal, "folder-open", "打开所在文件夹", "在系统文件管理器中定位该文件", false)
						if revealBtn.Clicked() {
							p.revealInExplorer(snap, fullPath)
						}
						dlBtn := compactKeycap(c, pal, "download", "下载 / 另存为", "将文件保存到本地", false)
						if dlBtn.Clicked() {
							p.downloadWorkspaceFile(snap, filePath, svc)
						}
						cpBtn := compactKeycap(c, pal, "copy", "复制路径", "复制文件完整路径", false)
						if cpBtn.Clicked() {
							svc.WriteClipboard(fullPath)
							p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
						}
						if isHeavy {
							btn := compactKeycap(c, pal, "eye", "打开富媒体预览", "切换到重型预览标签页", false)
							if btn.Clicked() {
								p.setPreviewSpec(heavySpec)
								p.OpenTab(state.SidecarPreview)
							}
						}
					})
				})
			case isReadingMode:
				p.renderMarkdownReadingView(c, pal, snap.width, doc, curContent)
			default:
				if isSplitMode {
					p.renderMarkdownSplitView(c, pal, doc, curContent)
				} else {
					doc.editorState.ReadOnly = false
					doc.editorState.SoftWrap = p.codeWrap
					doc.editorState.LineNumbers = p.codeLineNumbers
					doc.editorState.Font = ui.Font{Family: "monospace", Size: p.effectiveCodeFontSize()}
					doc.editorState.Theme = p.editorTheme(c, pal)
					editor.View(c, doc.editorState).Grow(1).FillWidth()
				}

				if p.codeSaveShortcut.Swap(false) && !p.isCodeSaving() {
					latest := bufferContent(doc.editorState.Buffer)
					p.triggerSave(snap, filePath, latest, latest != doc.origContent, svc)
				}
				if p.codeFindShortcut.Swap(false) {
					doc.findOpen = true
				}
				if p.codeGotoShortcut.Swap(false) {
					doc.gotoLineOpen = !doc.gotoLineOpen
				}

				// Compact Braun status footer in editable code/source/split mode.
				ui.Row(c).
					Height(24).
					FillWidth().
					Padding(0, 10).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.SidebarBg).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						switch {
						case codeSaving:
							theme.LiveSpinner(c, pal, 11)
							ui.Text(c, "正在保存…").FontSize(11).TextColor(pal.Orange).NoWrap()
						case dirty:
							theme.StatusDot(c, pal.Orange, 6)
							ui.Text(c, "已修改 · Ctrl+S 保存").FontSize(11).FontWeight(600).TextColor(pal.Orange).NoWrap()
						default:
							theme.StatusDot(c, pal.Emerald, 6)
							ui.Text(c, "可编辑 · Ctrl+S").FontSize(11).TextColor(pal.Muted).NoWrap()
						}
						ui.Text(c, langName).Font("monospace").FontSize(11).TextColor(pal.Subtle).NoWrap()
						ui.Box(c).Grow(1)

						// Line numbers compact toggle
						lnOn := p.codeLineNumbers != editor.LineNumbersOff
						lnBtn := ui.ButtonBase(c).
							Key("sidecar-footer-linenum").
							Padding(0, 4).
							Radius(4).
							Cursor(ui.CursorPointer).
							Label("切换行号").
							Tooltip("显示或隐藏行号").
							Shrink(0)
						lnCol := pal.Subtle
						if lnOn {
							lnCol = pal.Muted
						}
						if lnBtn.Hovered() {
							lnBtn.Background(pal.CardHover)
							lnCol = pal.Ink
						}
						lnBtn.Children(func() {
							txt := "行号"
							if !lnOn {
								txt = "无行号"
							}
							ui.Text(c, txt).Font("monospace").FontSize(10.5).TextColor(lnCol).NoWrap()
						})
						if lnBtn.Clicked() {
							if lnOn {
								p.codeLineNumbers = editor.LineNumbersOff
							} else {
								p.codeLineNumbers = editor.LineNumbersOn
							}
						}

						// Compact font size indicator (A- / size / A+)
						ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
							fDec := ui.ButtonBase(c).Key("sidecar-font-dec").Padding(0, 3).Radius(3).Cursor(ui.CursorPointer).Label("缩小字体").Tooltip("缩小字号 (Ctrl+-)")
							if fDec.Hovered() {
								fDec.Background(pal.CardHover)
							}
							fDec.Children(func() {
								ui.Text(c, "A-").Font("monospace").FontSize(10).TextColor(pal.Subtle).NoWrap()
							})
							if fDec.Clicked() {
								p.adjustCodeFontSize(-1.0)
							}

							ui.Text(c, fmt.Sprintf("%.0f", p.effectiveCodeFontSize())).Font("monospace").FontSize(10).TextColor(pal.Subtle).NoWrap()

							fInc := ui.ButtonBase(c).Key("sidecar-font-inc").Padding(0, 3).Radius(3).Cursor(ui.CursorPointer).Label("放大字体").Tooltip("放大字号 (Ctrl+=)")
							if fInc.Hovered() {
								fInc.Background(pal.CardHover)
							}
							fInc.Children(func() {
								ui.Text(c, "A+").Font("monospace").FontSize(10).TextColor(pal.Subtle).NoWrap()
							})
							if fInc.Clicked() {
								p.adjustCodeFontSize(1.0)
							}
						})

						// Clickable Ln/Col -> opens Go-to-Line bar
						posBtn := ui.ButtonBase(c).
							Key("sidecar-footer-pos").
							Padding(0, 4).
							Radius(4).
							Cursor(ui.CursorPointer).
							Label(fmt.Sprintf("Ln %d, Col %d", cursorLine, cursorCol)).
							Tooltip("点击跳转到指定行 (Ctrl+G)").
							Shrink(0)
						if posBtn.Hovered() {
							posBtn.Background(pal.CardHover)
						}
						posBtn.Children(func() {
							ui.Text(c, fmt.Sprintf("Ln %d, Col %d", cursorLine, cursorCol)).
								Font("monospace").
								FontSize(10.5).
								TextColor(pal.Subtle).
								NoWrap()
						})
						if posBtn.Clicked() {
							doc.gotoLineOpen = !doc.gotoLineOpen
						}

						ui.Text(c, fmt.Sprintf("%d 行", lineCount)).
							Font("monospace").
							FontSize(10.5).
							TextColor(pal.Muted).
							NoWrap()
					})
			}
		})
}

// renderMarkdownReadingView renders real Astrorder's Markdown Reading Mode:
// collapsible left "目录" TOC outline + clean full-height rendered Markdown document.
func (p *Panel) renderMarkdownReadingView(c *ui.Context, pal theme.Palette, sidecarWidth float32, doc *openFileDoc, src string) {
	headings := extractMarkdownHeadings(src)
	showTOC := len(headings) > 0
	tocWidth := float32(184)
	if sidecarWidth < 520 {
		tocWidth = 152
	} else if sidecarWidth >= 900 {
		tocWidth = 220
	}

	ui.Row(c).
		Key("sidecar-md-reading-row").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			if showTOC && doc.tocOpen {
				ui.Column(c).
					Key("sidecar-md-toc").
					Width(tocWidth).
					FillHeight().
					Shrink(0).
					Background(pal.SidebarBg).
					BorderWidth(0, 1, 0, 0).
					BorderColor(pal.Border).
					Children(func() {
						ui.Row(c).
							Height(34).
							FillWidth().
							Padding(0, 10).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Shrink(0).
							Children(func() {
								ui.Text(c, "目录").FontSize(11.5).FontWeight(620).TextColor(pal.Muted).NoWrap()
								hideBtn := ui.ButtonBase(c).
									Key("sidecar-toc-hide").
									Size(22, 22).
									Radius(5).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Cursor(ui.CursorPointer).
									Label("收起目录").
									Tooltip("收起目录").
									Shrink(0)
								if hideBtn.Hovered() {
									hideBtn.Background(pal.CardHover)
								}
								hideBtn.Children(func() {
									if svg := theme.Icon("panel-right-close"); svg != nil {
										ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Muted)
									}
								})
								if hideBtn.Clicked() {
									doc.tocOpen = false
								}
							})

						ui.Scroll(c).
							Key("sidecar-md-toc-scroll").
							Grow(1).
							FillWidth().
							Children(func() {
								ui.Column(c).
									FillWidth().
									Padding(2, 8, 12, 8).
									Gap(2).
									Children(func() {
										for i, h := range headings {
											active := i == doc.activeHeadingIdx
											indent := float32(0)
											if h.Level == 2 {
												indent = 10
											} else if h.Level >= 3 {
												indent = 20
											}
											rowBtn := ui.ButtonBase(c).
												Key(fmt.Sprintf("sidecar-toc-item-%d", i)).
												FillWidth().
												Padding(5, 8, 5, 8+indent).
												Radius(6).
												AlignItems(ui.Center).
												Cursor(ui.CursorPointer).
												Label(h.Title)
											txtCol := pal.Muted
											weight := 480
											if active {
												rowBtn.Background(pal.BlueSoft)
												txtCol = pal.Blue
												weight = 620
											} else if rowBtn.Hovered() {
												rowBtn.Background(pal.CardHover)
												txtCol = pal.Ink
											}
											rowBtn.Children(func() {
												ui.Text(c, h.Title).
													FontSize(11.5).
													FontWeight(weight).
													TextColor(txtCol).
													SingleLine().
													Ellipsis("…").
													Grow(1).
													MinWidth(0)
											})
											if rowBtn.Clicked() {
												doc.activeHeadingIdx = i
												scrollMarkdownToHeading(doc, src, h.Line)
											}
										}
									})
							})
					})
			} else if showTOC {
				// Slim collapsed TOC restore toggle strip
				ui.Column(c).
					Key("sidecar-md-toc-collapsed").
					Width(28).
					FillHeight().
					Shrink(0).
					Background(pal.SidebarBg).
					BorderWidth(0, 1, 0, 0).
					BorderColor(pal.Border).
					AlignItems(ui.Center).
					Padding(6, 0).
					Children(func() {
						showBtn := ui.ButtonBase(c).
							Key("sidecar-toc-show").
							Size(22, 22).
							Radius(5).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("展开目录").
							Tooltip("展开目录")
						if showBtn.Hovered() {
							showBtn.Background(pal.CardHover)
						}
						showBtn.Children(func() {
							if svg := theme.Icon("panel-right"); svg != nil {
								ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Muted)
							}
						})
						if showBtn.Clicked() {
							doc.tocOpen = true
						}
					})
			}

			// Clean full-height Markdown document reading surface
			p.mdOpts.Theme = theme.MarkdownTheme(pal)
			p.mdOpts.WrapCode = true
			ui.Scroll(c).
				Key("sidecar-md-preview-scroll-" + doc.path).
				TrackScroll(&doc.previewScroll).
				Grow(1).
				FillHeight().
				MinWidth(0).
				Background(pal.CardBg).
				Children(func() {
					ui.Column(c).
						FillWidth().
						Padding(22, 28, 36, 28).
						Children(func() {
							markdown.View(c, src, &p.mdOpts)
						})
				})
		})
}

func (p *Panel) syncFileDocEditor(c *ui.Context, pal theme.Palette, doc *openFileDoc, filePath, content string) {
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
		Font:            ui.Font{Family: "monospace", Size: p.effectiveCodeFontSize()},
		LineHeight:      1.5,
		Theme:           p.editorTheme(c, pal),
		Label:           "代码编辑器 " + pathBase(filePath),
		OnInput: func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputKeyDown && ev.Mods == ui.Cmd && !ev.Repeat {
				switch ev.Key {
				case ui.KeyS:
					p.codeSaveShortcut.Store(true)
					return true
				case ui.KeyF:
					p.codeFindShortcut.Store(true)
					return true
				case ui.KeyG:
					p.codeGotoShortcut.Store(true)
					return true
				}
			}
			return false
		},
	}
}

func (p *Panel) revertFileDoc(doc *openFileDoc, filePath string, svc ui.Services) {
	if doc != nil && doc.editorState != nil && doc.editorState.Buffer != nil {
		doc.editorState.Buffer.Set(doc.origContent)
		doc.editorState.Buffer.MarkSaved()
		doc.editorState.DiffBase = editor.NewBuffer(doc.origContent)
	}
	p.store.PushToast("已还原 "+pathBase(filePath)+" 的未保存修改", state.ToastInfo, 2*time.Second)
	svc.Invalidate()
}

func braunPrimaryKeycap(
	c *ui.Context,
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
		ink = ui.Hex("#FFFFFF")
		weight = 650
	}

	btn := ui.Row(c).
		Height(24).
		Padding(0, 8).
		Gap(4).
		AlignItems(ui.Center).
		Radius(6).
		Background(bg).
		Border(1, border).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(text).
		Shrink(0)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	if btn.Hovered() && !highlighted && !spinning {
		btn.Background(pal.CardHover).Border(1, pal.BorderStrong)
		ink = pal.Ink
	}
	btn.Children(func() {
		if spinning {
			theme.LiveSpinner(c, pal, 11)
		} else if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(c, svg).FontSize(11.5).TextColor(ink)
			}
		}
		ui.Text(c, text).FontSize(11.5).FontWeight(weight).TextColor(ink).NoWrap()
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

func (p *Panel) triggerSave(snap panelSnapshot, filePath, curContent string, dirty bool, svc ui.Services) {
	if !dirty {
		p.store.PushToast("当前文件无未保存修改", state.ToastInfo, 1800*time.Millisecond)
		return
	}
	if !p.canWriteFile() {
		p.store.PushToast("离线模式下无法保存文件", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	p.saveFileContent(snap, filePath, curContent, svc)
}

func (p *Panel) saveFileContent(snap panelSnapshot, filePath, content string, svc ui.Services) {
	reqID := p.fileSaveSeq.Add(1)
	fullPath := resolveFullPath(snap.workspace, filePath)
	writeFn := p.writeFileFn

	p.mu.Lock()
	p.codeSaving = true
	p.mu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		var err error
		if writeFn != nil {
			err = writeFn(ctx, fullPath, content, snap.sessionID, snap.connectionID)
		} else {
			err = p.client.WriteFile(ctx, fullPath, content, snap.sessionID, snap.connectionID)
		}
		if p.fileSaveSeq.Load() != reqID {
			return
		}

		p.mu.Lock()
		p.codeSaving = false
		if err == nil {
			p.codeSavedPath = filePath
			p.codeSavedContent = content
			p.codeHasSavedRes = true
			p.fileContentCache[filePath] = content
			// Invalidate git changes cache so Changes tab picks up the edit.
			p.loadedChangesFor = ""
		}
		p.mu.Unlock()

		if err != nil {
			p.store.Update(func(st *state.State) {
				st.Sidecar.Error = "保存文件失败: " + err.Error()
			})
			p.store.PushToast("保存失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.Update(func(st *state.State) {
				if st.Sidecar.SelectedFilePath == filePath {
					st.Sidecar.SelectedFileContent = content
				}
				st.Sidecar.Error = ""
			})
			p.store.PushToast("已保存 "+pathBase(filePath), state.ToastSuccess, 2500*time.Millisecond)
		}
		svc.Invalidate()
	}()
}

func (p *Panel) createWorkspaceFile(snap panelSnapshot, fullPath string, svc ui.Services) {
	reqID := p.fileSaveSeq.Add(1)
	writeFn := p.writeFileFn

	p.mu.Lock()
	p.codeSaving = true
	p.mu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		var err error
		if writeFn != nil {
			err = writeFn(ctx, fullPath, "", snap.sessionID, snap.connectionID)
		} else {
			err = p.client.WriteFile(ctx, fullPath, "", snap.sessionID, snap.connectionID)
		}
		if p.fileSaveSeq.Load() != reqID {
			return
		}

		p.mu.Lock()
		p.codeSaving = false
		if err == nil {
			p.codeSavedPath = fullPath
			p.codeSavedContent = ""
			p.codeHasSavedRes = true
			p.loadedFilesFor = ""
			p.loadedChangesFor = ""
		}
		p.mu.Unlock()

		if err != nil {
			p.store.Update(func(st *state.State) {
				st.Sidecar.Error = "创建文件失败: " + err.Error()
			})
			p.store.PushToast("创建文件失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.PushToast("已新建文件 "+pathBase(fullPath), state.ToastSuccess, 2500*time.Millisecond)
			if p.canFetch() {
				p.fetchFileTree(snap, svc)
			}
		}
		svc.Invalidate()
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

func fileEntryIcon(e api.FileTreeEntry, expanded bool, pal theme.Palette) (string, ui.Color) {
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
		".wasm", ".o", ".a", ".lib", ".obj", ".pdb", ".elf", ".class", ".jar", ".war", ".pyc", ".pyo",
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

func (p *Panel) fetchFileTree(snap panelSnapshot, svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Panel) fetchSubdir(snap panelSnapshot, dirPath string, svc ui.Services) {
	p.mu.Lock()
	if p.dirLoading[dirPath] {
		p.mu.Unlock()
		return
	}
	p.dirLoading[dirPath] = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		tree, err := p.client.GetFileTree(ctx, snap.workspace, dirPath, snap.sessionID, snap.connectionID, 2)
		p.mu.Lock()
		delete(p.dirLoading, dirPath)
		p.mu.Unlock()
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
		svc.Invalidate()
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

func (p *Panel) fetchFileContent(snap panelSnapshot, filePath string, svc ui.Services) {
	reqID := p.fileReadSeq.Add(1)
	p.mu.Lock()
	p.fileLoading = true
	p.fileLoadingMap[filePath] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		fullPath := resolveFullPath(snap.workspace, filePath)
		content, err := p.client.ReadFile(ctx, fullPath, snap.sessionID, snap.connectionID)
		p.mu.Lock()
		delete(p.fileLoadingMap, filePath)
		if p.fileReadSeq.Load() == reqID {
			p.fileLoading = false
		}
		if err == nil {
			p.fileContentCache[filePath] = content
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
			if st.Sidecar.SelectedFilePath == filePath {
				st.Sidecar.SelectedFileContent = content
				st.Sidecar.Error = ""
			}
		})
		svc.Invalidate()
	}()
}

func (p *Panel) fetchSearchFiles(snap panelSnapshot, query string, svc ui.Services) {
	reqID := p.searchSeq.Add(1)
	p.mu.Lock()
	p.searchLoading = true
	p.searchQuerySent = query
	p.mu.Unlock()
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
		svc.Invalidate()
	}()
}
