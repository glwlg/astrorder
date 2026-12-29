package sidecar

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type fileContentMatch struct {
	Path    string
	RelPath string
	Name    string
	Line    int
	Snippet string
}

func sidecarPopoverMenuOptions(pal theme.Palette) ui.PopoverMenuOptions {
	shadow := ui.RGBA(18, 19, 24, 0.16)
	if pal.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.52)
	}
	return ui.PopoverMenuOptions{
		Panel: func(panel ui.Element) {
			panel.Background(pal.CardBg).
				Border(1, pal.BorderStrong).
				Radius(10).
				Padding(4).
				NoShadow().
				Shadow(0, 12, 28, -4, shadow)
		},
		Item: func(item ui.Element) {
			item.Padding(6, 10).Radius(6).FontSize(12.5)
		},
	}
}

func sidecarPopoverMenuButtonOptions(pal theme.Palette) ui.PopoverMenuButtonOptions {
	opts := sidecarPopoverMenuOptions(pal)
	return ui.PopoverMenuButtonOptions{
		At:    ui.AnchorBottomEnd,
		Self:  ui.AnchorTopEnd,
		Panel: opts.Panel,
		Item:  opts.Item,
	}
}

// --- Workspace Header, Breadcrumb & Toolbar (FileTreeViewer.tsx 1:1) ---

func (p *Panel) renderFileExplorerHeader(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	rootLabel := strings.TrimSpace(snap.projectName)
	if rootLabel == "" {
		rootLabel = pathBase(snap.workspace)
	}
	if rootLabel == "" {
		rootLabel = "工作区文件"
	}
	rootFull := strings.TrimSpace(snap.sidecar.FileTree.Root)
	if rootFull == "" {
		rootFull = strings.TrimSpace(snap.workspace)
	}

	p.mu.Lock()
	mutating := p.fileMutating
	p.mu.Unlock()

	// Row 1: Workspace breadcrumb bar + File Explorer action toolbar
	ui.Row(c).
		Key("sidecar-file-explorer-header").
		FillWidth().
		Height(36).
		Padding(0, 8).
		Gap(3).
		AlignItems(ui.Center).
		Background(pal.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Workspace breadcrumb / root indicator
			ui.Row(c).
				Grow(1).
				MinWidth(0).
				Gap(5).
				AlignItems(ui.Center).
				Tooltip(rootFull).
				Children(func() {
					if svg := theme.Icon("folder-open"); svg != nil {
						ui.Icon(c, svg).FontSize(13.5).TextColor(pal.Amber).Shrink(0)
					}
					crumbText := rootLabel
					if p.selectedTreePath != "" {
						if rel := displayRelPath(snap.workspace, p.selectedTreePath); rel != "" && rel != p.selectedTreePath {
							if dir := pathDir(rel); dir != "" {
								crumbText = rootLabel + " / " + dir
							}
						}
					}
					ui.Text(c, crumbText).
						FontSize(12).
						FontWeight(620).
						TextColor(pal.Ink).
						SingleLine().
						Ellipsis("…").
						Grow(1).
						MinWidth(0)
				})

			if mutating {
				theme.LiveSpinner(c, pal, 13)
			}

			// 新建文件 (toggles existing inline bar for seamless keyboard & test compatibility)
			newFileBtn := iconKeycapSized(c, pal, "plus", "新建文件", "在工作区新建文件", p.newFileOpen, 24)
			if newFileBtn.Clicked() {
				p.newFileOpen = !p.newFileOpen
				if !p.newFileOpen {
					p.newFilePath = ""
				}
			}

			// 新建文件夹 (POST /api/v1/files/mkdir)
			newDirBtn := iconKeycapSized(c, pal, "folder", "新建文件夹", "新建文件夹", false, 24)
			if newDirBtn.Clicked() {
				p.openNewFolderModal(snap, p.defaultParentDir(snap))
			}

			// 上传文件 (POST /api/v1/files/upload via native file picker)
			uploadBtn := ui.ButtonBase(c).
				Key("sidecar-file-upload-btn").
				Size(24, 24).
				Center().
				Radius(7).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Cursor(ui.CursorPointer).
				Label("上传文件").
				Tooltip("上传文件到当前目录（也支持直接拖入文件）").
				Shrink(0)
			upInk := pal.Muted
			if uploadBtn.Hovered() {
				uploadBtn.Background(pal.CardHover)
				upInk = pal.Ink
			}
			uploadBtn.Children(func() {
				if svg := theme.Icon("arrow-down"); svg != nil {
					ui.Icon(c, svg).FontSize(12).TextColor(upInk).Rotate(180)
				}
			})
			if uploadBtn.Clicked() {
				p.triggerUploadFilesDialog(snap, p.defaultParentDir(snap), svc)
			}

			// 展开/折叠全部目录
			expandLabel := "展开全部"
			expandTip := "展开全部已加载目录"
			expandIcon := "chevron-down"
			if p.allDirsExpanded {
				expandLabel = "折叠全部"
				expandTip = "折叠全部目录"
				expandIcon = "chevron-up"
			}
			expandBtn := iconKeycapSized(c, pal, expandIcon, expandLabel, expandTip, p.allDirsExpanded, 24)
			if expandBtn.Clicked() {
				p.toggleExpandAllDirs(snap.sidecar.FileTree.Items)
			}

			// 显示/隐藏隐藏文件 (dotfiles)
			hideLabel := "隐藏文件"
			hideTip := "当前显示隐藏文件（点击隐藏以 . 开头的文件）"
			if p.hideHiddenFiles {
				hideTip = "当前已隐藏点文件（点击显示隐藏文件）"
			}
			hideBtn := iconKeycapSized(c, pal, "eye", hideLabel, hideTip, !p.hideHiddenFiles, 24)
			if hideBtn.Clicked() {
				p.hideHiddenFiles = !p.hideHiddenFiles
				if p.canFetch() {
					p.fetchFileTree(snap, svc)
				}
			}

			// 在系统文件管理器中打开根目录
			if rootFull != "" {
				openRootBtn := iconKeycapSized(c, pal, "external-link", "在文件管理器中打开根目录", "在系统文件管理器中打开工作区目录", false, 24)
				if openRootBtn.Clicked() {
					p.openWorkspaceRootInExplorer(snap, rootFull)
				}
			}

			// 刷新文件列表
			refreshBtn := iconKeycapSized(c, pal, "refresh", "刷新文件列表", "刷新工作区文件树", false, 24)
			if refreshBtn.Clicked() && p.canFetch() {
				p.fetchFileTree(snap, svc)
				p.fetchGitStatusSilent(snap, svc)
			}
		})
}

func (p *Panel) renderFileSearchModeToggle(c *ui.Context, pal theme.Palette) {
	mode := p.effectiveFileSearchMode()
	ui.Row(c).
		Key("sidecar-file-search-mode").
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
				{"name", "文件名", "按文件名和路径筛选搜索"},
				{"content", "内容", "按文件内容搜索并跳转到匹配行"},
			} {
				active := mode == opt.val
				btn := ui.ButtonBase(c).
					Key("sidecar-search-mode-"+opt.val).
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
				col := pal.Muted
				weight := 500
				if active {
					btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
					col = pal.Ink
					weight = 620
				} else if btn.Hovered() {
					btn.Background(pal.CardHover)
					col = pal.Ink
				}
				btn.Children(func() {
					ui.Text(c, opt.label).FontSize(11).FontWeight(weight).TextColor(col).NoWrap()
				})
				if btn.Clicked() && mode != opt.val {
					p.fileSearchMode = opt.val
					p.lastFileQuery = "" // force re-run search for new mode
				}
			}
		})
}

func (p *Panel) effectiveFileSearchMode() string {
	if p.fileSearchMode == "content" {
		return "content"
	}
	return "name"
}

func (p *Panel) toggleExpandAllDirs(items []api.FileTreeEntry) {
	if p.allDirsExpanded {
		p.expandedDirs = make(map[string]bool)
		p.allDirsExpanded = false
		return
	}
	var walk func(entries []api.FileTreeEntry)
	walk = func(entries []api.FileTreeEntry) {
		for _, e := range entries {
			if e.IsDir {
				p.expandedDirs[e.Path] = true
				if e.Children != nil {
					walk(*e.Children)
				}
			}
		}
	}
	walk(items)
	p.allDirsExpanded = true
}

func (p *Panel) defaultParentDir(snap panelSnapshot) string {
	baseRoot := strings.TrimSpace(snap.sidecar.FileTree.Root)
	if baseRoot == "" {
		baseRoot = strings.TrimSpace(snap.workspace)
	}
	sel := strings.TrimSpace(p.selectedTreePath)
	if sel == "" {
		return baseRoot
	}
	if entry, ok := findTreeEntryByPath(snap.sidecar.FileTree.Items, sel); ok {
		if entry.IsDir {
			return entry.Path
		}
		if parent := pathDir(entry.Path); parent != "" {
			return parent
		}
	}
	if parent := pathDir(sel); parent != "" {
		return parent
	}
	return baseRoot
}

func findTreeEntryByPath(entries []api.FileTreeEntry, target string) (api.FileTreeEntry, bool) {
	for _, e := range entries {
		if sameNormalizedPath(e.Path, target) {
			return e, true
		}
		if e.Children != nil {
			if found, ok := findTreeEntryByPath(*e.Children, target); ok {
				return found, true
			}
		}
	}
	return api.FileTreeEntry{}, false
}

func sameNormalizedPath(a, b string) bool {
	na := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(a), `\`, "/"), "/")
	nb := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(b), `\`, "/"), "/")
	return na != "" && na == nb
}

func isHiddenEntryName(name string) bool {
	n := strings.TrimSpace(name)
	return strings.HasPrefix(n, ".") && n != "." && n != ".."
}

func joinChildPath(parentDir, name string) string {
	parent := strings.TrimSpace(parentDir)
	child := strings.TrimSpace(name)
	if parent == "" {
		return child
	}
	if strings.Contains(parent, `\`) && !strings.Contains(parent, "/") {
		return strings.TrimRight(parent, `\`) + `\` + strings.ReplaceAll(child, "/", `\`)
	}
	return strings.TrimRight(parent, "/") + "/" + strings.TrimLeft(child, "/")
}

// revealFileInTree switches to SidecarFiles, expands all ancestor directories of filePath
// so the target node is immediately visible, and marks it selected.
func (p *Panel) revealFileInTree(snap panelSnapshot, filePath string) {
	if p == nil || p.store == nil {
		return
	}
	clean := strings.TrimSpace(filePath)
	if clean != "" {
		p.selectedTreePath = clean
		p.expandAncestorsForPath(snap.sidecar.FileTree.Items, clean, snap.workspace)
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = clean
		})
	}
	p.OpenTab(state.SidecarFiles)
}

func (p *Panel) expandAncestorsForPath(items []api.FileTreeEntry, target, workspace string) {
	if p.expandedDirs == nil {
		p.expandedDirs = make(map[string]bool)
	}
	targetRel := displayRelPath(workspace, target)
	var walk func(entries []api.FileTreeEntry) bool
	walk = func(entries []api.FileTreeEntry) bool {
		for _, e := range entries {
			if sameNormalizedPath(e.Path, target) || (targetRel != "" && displayRelPath(workspace, e.Path) == targetRel) {
				return true
			}
			if e.IsDir && e.Children != nil {
				if walk(*e.Children) {
					p.expandedDirs[e.Path] = true
					return true
				}
			}
		}
		return false
	}
	if walk(items) {
		return
	}
	// Fallback: mark path prefixes as expanded so lazy subdirs expand cleanly.
	cur := pathDir(target)
	wsNorm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), `\`, "/"), "/")
	for i := 0; i < 12 && cur != ""; i++ {
		p.expandedDirs[cur] = true
		if wsNorm != "" && strings.TrimRight(strings.ReplaceAll(cur, `\`, "/"), "/") == wsNorm {
			break
		}
		next := pathDir(cur)
		if next == cur {
			break
		}
		cur = next
	}
}

// --- Git Status Badges in File Tree ---

func buildGitStatusMap(snap panelSnapshot) map[string]string {
	if len(snap.sidecar.GitStatus.Files) == 0 {
		return nil
	}
	out := make(map[string]string, len(snap.sidecar.GitStatus.Files)*2)
	for _, f := range snap.sidecar.GitStatus.Files {
		st := strings.TrimSpace(f.Status)
		if st == "" {
			continue
		}
		rel := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(f.Path), `\`, "/"), "./")
		if rel != "" {
			out[rel] = st
			if full := resolveFullPath(snap.workspace, rel); full != "" {
				out[strings.ReplaceAll(full, `\`, "/")] = st
			}
		}
	}
	return out
}

func lookupGitStatusBadge(gitMap map[string]string, workspace, entryPath string) string {
	if len(gitMap) == 0 {
		return ""
	}
	norm := strings.ReplaceAll(strings.TrimSpace(entryPath), `\`, "/")
	if st, ok := gitMap[norm]; ok {
		return st
	}
	if rel := displayRelPath(workspace, norm); rel != "" {
		if st, ok := gitMap[rel]; ok {
			return st
		}
	}
	return ""
}

func gitStatusBadgeStyle(status string, pal theme.Palette) (label string, fg, bg ui.Color) {
	s := strings.ToUpper(strings.TrimSpace(status))
	switch {
	case s == "?" || s == "??":
		return "U", pal.Blue, pal.BlueSoft
	case strings.Contains(s, "A"):
		return "A", pal.Emerald, pal.EmeraldSoft
	case strings.Contains(s, "D"):
		return "D", pal.Red, pal.RedSoft
	case strings.Contains(s, "R"):
		return "R", pal.Violet, pal.SelectedBg
	default:
		return "M", pal.Amber, pal.AmberSoft
	}
}

func (p *Panel) fetchGitStatusSilent(snap panelSnapshot, svc ui.Services) {
	if !p.canFetch() {
		return
	}
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		status, err := p.client.GetGitStatus(ctx, snap.workspace, snap.sessionID, snap.connectionID, false)
		if err != nil {
			return
		}
		p.store.Update(func(st *state.State) {
			if st.ActiveSessionKey != snap.sessionKey {
				return
			}
			st.Sidecar.GitStatus = status
		})
		svc.Invalidate()
	}()
}

// --- Row Context Menu & Actions (FileTreeViewer.tsx 1:1) ---

func (p *Panel) buildFileEntryMenu(
	m *ui.Menu,
	snap panelSnapshot,
	entry api.FileTreeEntry,
	expanded bool,
	svc ui.Services,
) {
	fullPath := resolveFullPath(snap.workspace, entry.Path)
	relPath := displayRelPath(snap.workspace, fullPath)
	if relPath == "" {
		relPath = entry.Name
	}

	if entry.IsDir {
		toggleLbl := "展开目录"
		if expanded {
			toggleLbl = "折叠目录"
		}
		if m.Item(toggleLbl).Chosen() {
			nextExpanded := !expanded
			p.expandedDirs[entry.Path] = nextExpanded
			if nextExpanded && entry.Children == nil && p.canFetch() {
				p.fetchSubdir(snap, entry.Path, svc)
			}
		}
		if m.Item("在此新建文件").Chosen() {
			p.openNewFileModal(snap, fullPath)
		}
		if m.Item("在此新建文件夹").Chosen() {
			p.openNewFolderModal(snap, fullPath)
		}
		if m.Item("上传文件到此目录").Chosen() {
			p.triggerUploadFilesDialog(snap, fullPath, svc)
		}
		m.Separator()
		if m.Item("引用目录到对话").Chosen() {
			p.quoteFilePathToComposer(snap, fullPath)
		}
		if snap.connectionID == "" || snap.connectionID == "local" {
			if m.Item("在文件管理器中打开").Chosen() {
				p.openWorkspaceRootInExplorer(snap, fullPath)
			}
		}
		m.Separator()
		if m.Item("复制全路径").Chosen() {
			svc.WriteClipboard(fullPath)
			p.store.PushToast("全路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
		}
		if m.Item("复制相对路径").Chosen() {
			svc.WriteClipboard(relPath)
			p.store.PushToast("相对路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
		}
		if m.Item("复制文件夹名").Chosen() {
			svc.WriteClipboard(entry.Name)
			p.store.PushToast("已复制名称: "+entry.Name, state.ToastSuccess, 2*time.Second)
		}
		m.Separator()
		if m.Item("重命名").Chosen() {
			p.openRenameModal(snap, entry)
		}
		if m.Item("删除文件夹").Danger().Chosen() {
			p.openDeleteModal(snap, entry)
		}
		return
	}

	// File menu items
	if m.Item("打开预览").Chosen() {
		p.selectFile(snap, entry.Path, svc)
	}

	// Contextual "打开方式" submenu for multi-viewer file types
	if p.hasAlternateViewers(entry.Path) {
		m.Submenu("打开方式", func(sub *ui.Menu) {
			p.buildOpenWithSubmenu(sub, snap, entry, svc)
		})
	}

	// Direct DBX shortcut for SQL files
	if isSQLFile(entry.Path) && p.store.IsPluginEnabled("dbx-viewer") {
		if m.Item("在 DBX 数据库中打开").Chosen() {
			p.openSQLFileInDBX(snap, entry.Path, svc)
		}
	}

	m.Separator()
	if m.Item("引用到对话").Chosen() {
		p.quoteFilePathToComposer(snap, fullPath)
	}
	if m.Item("作为附件添加到对话").Chosen() {
		p.attachFileToComposer(snap, entry.Path, svc)
	}
	m.Separator()
	if m.Item("用系统默认应用打开").Chosen() {
		p.openFileViaSystemAPI(snap, fullPath, "open")
	}
	if snap.connectionID == "" || snap.connectionID == "local" {
		if m.Item("在文件管理器中显示").Chosen() {
			p.revealInExplorer(snap, fullPath)
		}
	}
	if m.Item("复制文件 (剪贴板)").Trailing("Ctrl+C").Chosen() {
		p.stageCopyFilesToClipboard(snap, []string{fullPath}, svc)
	}
	if m.Item("下载 / 另存为").Chosen() {
		p.downloadWorkspaceFile(snap, entry.Path, svc)
	}
	m.Separator()
	if m.Item("复制全路径").Chosen() {
		svc.WriteClipboard(fullPath)
		p.store.PushToast("全路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
	}
	if m.Item("复制相对路径").Chosen() {
		svc.WriteClipboard(relPath)
		p.store.PushToast("相对路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
	}
	if m.Item("复制文件名").Chosen() {
		svc.WriteClipboard(entry.Name)
		p.store.PushToast("已复制文件名: "+entry.Name, state.ToastSuccess, 2*time.Second)
	}
	m.Separator()
	if m.Item("重命名").Chosen() {
		p.openRenameModal(snap, entry)
	}
	if m.Item("删除").Danger().Chosen() {
		p.openDeleteModal(snap, entry)
	}
}

func (p *Panel) hasAlternateViewers(filePath string) bool {
	if isMarkdownFile(filePath) || isNativeSheetFile(filePath) || isMermaidFile(filePath) || isSVGFile(filePath) {
		return true
	}
	if isSQLFile(filePath) && p.store != nil && p.store.IsPluginEnabled("dbx-viewer") {
		return true
	}
	if kind, ok := plugins_host.IsHeavyWebFile(filePath); ok && isTextInspectableHeavyKind(kind) {
		return true
	}
	return false
}

func (p *Panel) buildOpenWithSubmenu(sub *ui.Menu, snap panelSnapshot, entry api.FileTreeEntry, svc ui.Services) {
	fullPath := resolveFullPath(snap.workspace, entry.Path)
	switch {
	case isMarkdownFile(entry.Path):
		if sub.Item("Markdown 阅读视图").Chosen() {
			p.openFileInMode(snap, entry.Path, "preview", svc)
		}
		if sub.Item("Markdown 分栏对照编辑").Chosen() {
			p.openFileInMode(snap, entry.Path, "split", svc)
		}
		if sub.Item("源码编辑器").Chosen() {
			p.openFileInMode(snap, entry.Path, "source", svc)
		}
	case isNativeSheetFile(entry.Path):
		if sub.Item("原生电子表格视图").Chosen() {
			p.setOfficeMode(entry.Path, officeModeSheet)
			p.store.Update(func(st *state.State) { st.Sidecar.SelectedFilePath = entry.Path })
			p.OpenTab(state.SidecarPreview)
		}
		if sub.Item("Web 图表 / 透视视图").Chosen() {
			p.openSheetInWebView(snap, entry.Path)
		}
		if sub.Item("源码编辑器").Chosen() {
			p.openFileAsSourceCode(snap, entry.Path, svc)
		}
	case isMermaidFile(entry.Path), isSVGFile(entry.Path):
		if sub.Item("图表 / 图形预览").Chosen() {
			p.openRichDiagramPreview(snap, entry.Path, "", svc)
		}
		if sub.Item("源码编辑器").Chosen() {
			p.openFileAsSourceCode(snap, entry.Path, svc)
		}
	case isSQLFile(entry.Path):
		if p.store != nil && p.store.IsPluginEnabled("dbx-viewer") {
			if sub.Item("DBX 数据库工作台").Chosen() {
				p.openSQLFileInDBX(snap, entry.Path, svc)
			}
		}
		if sub.Item("代码编辑器").Chosen() {
			p.openFileAsSourceCode(snap, entry.Path, svc)
		}
	default:
		if spec, ok := plugins_host.ViewerSpecForFile(entry.Path, fullPath, snap.sessionID, snap.connectionID); ok {
			if sub.Item("富媒体预览 ("+plugins_host.KindDisplayLabel(spec.Kind)+")").Chosen() {
				p.setPreviewSpec(spec)
				p.store.Update(func(st *state.State) { st.Sidecar.SelectedFilePath = entry.Path })
				p.OpenTab(state.SidecarPreview)
			}
			if isTextInspectableHeavyKind(spec.Kind) {
				if sub.Item("源码编辑器").Chosen() {
					p.openFileAsSourceCode(snap, entry.Path, svc)
				}
			}
		}
	}
}

func (p *Panel) openFileInMode(snap panelSnapshot, filePath, mode string, svc ui.Services) {
	if doc := p.fileDocs[filePath]; doc != nil {
		doc.mdMode = mode
	} else {
		p.fileDocs[filePath] = &openFileDoc{
			path:    filePath,
			mdMode:  mode,
			tocOpen: true,
		}
	}
	p.openFileAsSourceCode(snap, filePath, svc)
}

func (p *Panel) openFileAsSourceCode(snap panelSnapshot, filePath string, svc ui.Services) {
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

func (p *Panel) openSQLFileInDBX(snap panelSnapshot, filePath string, svc ui.Services) {
	if cached, ok := p.cachedFileContent(filePath); ok && strings.TrimSpace(cached) != "" {
		p.OpenDBXWithSQL(pathBase(filePath), cached)
		return
	}
	if !p.canFetch() {
		p.OpenDBXWithSQL(pathBase(filePath), "")
		return
	}
	fullPath := resolveFullPath(snap.workspace, filePath)
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		content, err := p.client.ReadFile(ctx, fullPath, snap.sessionID, snap.connectionID)
		if err != nil {
			p.store.PushToast("读取 SQL 文件失败: "+err.Error(), state.ToastError, 3*time.Second)
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.fileContentCache[filePath] = content
		p.mu.Unlock()
		p.OpenDBXWithSQL(pathBase(filePath), content)
		svc.Invalidate()
	}()
}

// --- Quote & Attach to Chat Composer ---

func (p *Panel) quoteToComposer(text, toastMsg string) {
	if p == nil || p.store == nil || strings.TrimSpace(text) == "" {
		return
	}
	p.store.Update(func(s *state.State) {
		if strings.TrimSpace(s.Composer.Input) == "" {
			s.Composer.Input = text
		} else {
			sep := "\n"
			if strings.HasSuffix(s.Composer.Input, " ") || strings.HasSuffix(s.Composer.Input, "\n") {
				sep = ""
			}
			s.Composer.Input = s.Composer.Input + sep + text
		}
	})
	if toastMsg != "" {
		p.store.PushToast(toastMsg, state.ToastSuccess, 2200*time.Millisecond)
	}
}

func (p *Panel) quoteFilePathToComposer(snap panelSnapshot, fullPath string) {
	rel := displayRelPath(snap.workspace, fullPath)
	if rel == "" {
		rel = fullPath
	}
	p.quoteToComposer(fmt.Sprintf("@%s ", rel), "已引用到对话输入框: "+pathBase(rel))
}

func (p *Panel) quoteSelectionOrFileToComposer(snap panelSnapshot, filePath, selected, lang string, startLine, endLine int) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	rel := displayRelPath(snap.workspace, fullPath)
	if rel == "" {
		rel = pathBase(filePath)
	}
	trimmedSel := strings.TrimSpace(selected)
	if trimmedSel == "" {
		p.quoteToComposer(fmt.Sprintf("参考 `%s` ", rel), "已引用文件到对话输入框: "+pathBase(rel))
		return
	}
	if len([]rune(trimmedSel)) > 1200 {
		trimmedSel = string([]rune(trimmedSel)[:1200]) + "\n…"
	}
	loc := rel
	if startLine > 0 {
		if endLine > startLine {
			loc = fmt.Sprintf("%s#L%d-L%d", rel, startLine, endLine)
		} else {
			loc = fmt.Sprintf("%s#L%d", rel, startLine)
		}
	}
	fenceLang := strings.ToLower(strings.TrimSpace(lang))
	if fenceLang == "plain text" || fenceLang == "plaintext" {
		fenceLang = ""
	}
	snippet := fmt.Sprintf("参考 `%s`：\n```%s\n%s\n```\n", loc, fenceLang, trimmedSel)
	p.quoteToComposer(snippet, "已引用选中片段到对话输入框")
}

func (p *Panel) attachFileToComposer(snap panelSnapshot, filePath string, svc ui.Services) {
	if p == nil || p.store == nil {
		return
	}
	fullPath := resolveFullPath(snap.workspace, filePath)
	name := pathBase(fullPath)
	if name == "" {
		name = "file"
	}
	mediaType := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	if !p.canFetch() {
		// Offline fallback: stage directly if local path is readable.
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			p.store.PushToast("离线模式下无法附加文件: "+err.Error(), state.ToastWarning, 3*time.Second)
			return
		}
		att := api.Attachment{
			ID:        fmt.Sprintf("local-%d", time.Now().UnixNano()),
			Name:      name,
			MediaType: mediaType,
			Size:      int64(len(raw)),
		}
		p.appendComposerAttachment(att, raw)
		p.store.PushToast("已添加附件: "+name, state.ToastSuccess, 2200*time.Millisecond)
		svc.Invalidate()
		return
	}

	p.store.PushToast("正在添加附件 "+name+"…", state.ToastInfo, 1800*time.Millisecond)
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		raw, ct, err := p.client.ReadFileBytes(ctx, fullPath, snap.sessionID, snap.connectionID, 20*1024*1024)
		if err != nil {
			p.store.PushToast("读取附件失败: "+err.Error(), state.ToastError, 3200*time.Millisecond)
			svc.Invalidate()
			return
		}
		if strings.TrimSpace(ct) != "" {
			mediaType = ct
		}
		att, err := p.client.UploadAttachment(ctx, name, mediaType, raw)
		if err != nil {
			p.store.PushToast("上传附件失败: "+err.Error(), state.ToastError, 3200*time.Millisecond)
			svc.Invalidate()
			return
		}
		p.appendComposerAttachment(att, raw)
		p.store.PushToast("已作为附件添加到对话: "+name, state.ToastSuccess, 2500*time.Millisecond)
		svc.Invalidate()
	}()
}

func (p *Panel) appendComposerAttachment(att api.Attachment, raw []byte) {
	p.store.Update(func(st *state.State) {
		key := att.ID
		if key == "" {
			key = fmt.Sprintf("att-%d-%s", time.Now().UnixNano(), att.Name)
		}
		var previewBytes []byte
		if len(raw) <= 2*1024*1024 {
			previewBytes = append([]byte(nil), raw...)
		}
		st.Composer.Attachments = append(st.Composer.Attachments, state.ComposerAttachment{
			Key:        key,
			Attachment: att,
			RawBytes:   previewBytes,
		})
	})
}

// --- File Mutations: Mkdir, New File, Rename, Delete, Upload, Stage, Download, Open ---

func (p *Panel) openNewFileModal(snap panelSnapshot, parentDir string) {
	p.fileModalKind = "new-file"
	p.fileModalParentDir = parentDir
	p.fileModalTarget = api.FileTreeEntry{}
	p.fileModalInput = ""
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpen = true
}

func (p *Panel) openNewFolderModal(snap panelSnapshot, parentDir string) {
	p.fileModalKind = "new-dir"
	p.fileModalParentDir = parentDir
	p.fileModalTarget = api.FileTreeEntry{}
	p.fileModalInput = ""
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpen = true
}

func (p *Panel) openRenameModal(snap panelSnapshot, entry api.FileTreeEntry) {
	p.fileModalKind = "rename"
	p.fileModalParentDir = pathDir(resolveFullPath(snap.workspace, entry.Path))
	p.fileModalTarget = entry
	p.fileModalInput = entry.Name
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpen = true
}

func (p *Panel) openDeleteModal(snap panelSnapshot, entry api.FileTreeEntry) {
	p.fileModalKind = "delete"
	p.fileModalParentDir = ""
	p.fileModalTarget = entry
	p.fileModalInput = ""
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpen = true
}

func (p *Panel) renderFileModals(c *ui.Context, pal theme.Palette, svc ui.Services) {
	if !p.fileModalOpen || p.fileModalKind == "" {
		return
	}
	kind := p.fileModalKind
	snap := p.fileModalSnap
	ui.DialogBase(c.Key("sidecar-file-modal-"+kind), &p.fileModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.OverlayBackdrop)
		panel.Width(356).
			Padding(18).
			Gap(12).
			Radius(12).
			Background(pal.CardBg).
			Border(1, pal.BorderStrong)

		switch kind {
		case "new-file":
			p.renderModalNewFileBody(c, pal, snap, svc)
		case "new-dir":
			p.renderModalNewFolderBody(c, pal, snap, svc)
		case "rename":
			p.renderModalRenameBody(c, pal, snap, svc)
		case "delete":
			p.renderModalDeleteBody(c, pal, snap, svc)
		}
	})
}

func (p *Panel) renderModalParentBadge(c *ui.Context, pal theme.Palette, snap panelSnapshot, parentDir string) {
	if strings.TrimSpace(parentDir) == "" {
		return
	}
	rel := displayRelPath(snap.workspace, parentDir)
	if rel == "" {
		rel = parentDir
	}
	ui.Row(c).
		FillWidth().
		Padding(5, 8).
		Gap(5).
		Radius(7).
		Background(pal.WellBg).
		Border(1, pal.Border).
		AlignItems(ui.Center).
		Children(func() {
			if svg := theme.Icon("folder"); svg != nil {
				ui.Icon(c, svg).FontSize(12).TextColor(pal.Amber).Shrink(0)
			}
			ui.Text(c, rel).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().TruncateStart().Grow(1)
		})
}

func (p *Panel) renderModalNewFileBody(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	ui.Text(c, "新建文件").FontSize(14.5).FontWeight(650).TextColor(pal.Ink)
	p.renderModalParentBadge(c, pal, snap, p.fileModalParentDir)

	submit := func() {
		raw := strings.TrimSpace(p.fileModalInput)
		if raw == "" {
			p.store.PushToast("请输入文件名称", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		if strings.ContainsAny(raw, `/\`) {
			p.store.PushToast("文件名不能包含路径分隔符", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		fullPath := joinChildPath(p.fileModalParentDir, raw)
		initial := ""
		if strings.HasSuffix(strings.ToLower(raw), ".md") {
			stem := strings.TrimSuffix(raw, path.Ext(raw))
			initial = "# " + stem + "\n\n"
		}
		p.fileModalOpen = false
		p.fileModalInput = ""
		if p.fileModalParentDir != "" {
			p.expandedDirs[p.fileModalParentDir] = true
		}
		p.createWorkspaceFileWithContent(snap, fullPath, initial, svc)
	}

	in := ui.TextInput(c.Key(p.fileModalEpoch), &p.fileModalInput).
		FillWidth().
		AutoFocus().
		Placeholder("例如：notes.md 或 handler.go").
		Label("新文件名称")
	if in.Submitted() {
		submit()
	}

	ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
		cancelBtn := modalSecondaryBtn(c, pal, "取消", "取消新建文件")
		if cancelBtn.Clicked() {
			p.fileModalOpen = false
		}
		okBtn := modalPrimaryBtn(c, pal, "创建并打开", "确认新建文件", false)
		if okBtn.Clicked() {
			submit()
		}
	})
}

func (p *Panel) renderModalNewFolderBody(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	ui.Text(c, "新建文件夹").FontSize(14.5).FontWeight(650).TextColor(pal.Ink)
	p.renderModalParentBadge(c, pal, snap, p.fileModalParentDir)

	submit := func() {
		name := strings.TrimSpace(p.fileModalInput)
		if name == "" {
			p.store.PushToast("请输入文件夹名称", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			p.store.PushToast("文件夹名称不合法", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		parentDir := p.fileModalParentDir
		p.fileModalOpen = false
		p.fileModalInput = ""
		if parentDir != "" {
			p.expandedDirs[parentDir] = true
		}
		p.createWorkspaceDirectory(snap, parentDir, name, svc)
	}

	in := ui.TextInput(c.Key(p.fileModalEpoch), &p.fileModalInput).
		FillWidth().
		AutoFocus().
		Placeholder("例如：docs 或 components").
		Label("文件夹名称")
	if in.Submitted() {
		submit()
	}

	ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
		cancelBtn := modalSecondaryBtn(c, pal, "取消", "取消新建文件夹")
		if cancelBtn.Clicked() {
			p.fileModalOpen = false
		}
		okBtn := modalPrimaryBtn(c, pal, "创建文件夹", "确认新建文件夹", false)
		if okBtn.Clicked() {
			submit()
		}
	})
}

func (p *Panel) renderModalRenameBody(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	ui.Text(c, "重命名").FontSize(14.5).FontWeight(650).TextColor(pal.Ink)
	target := p.fileModalTarget

	submit := func() {
		nextName := strings.TrimSpace(p.fileModalInput)
		if nextName == "" || nextName == target.Name {
			p.fileModalOpen = false
			return
		}
		if strings.ContainsAny(nextName, `/\`) || nextName == "." || nextName == ".." {
			p.store.PushToast("名称不能包含路径分隔符", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		p.fileModalOpen = false
		p.renameWorkspaceEntry(snap, target, nextName, svc)
	}

	in := ui.TextInput(c.Key(p.fileModalEpoch), &p.fileModalInput).
		FillWidth().
		AutoFocus().
		Placeholder("输入新名称").
		Label("重命名输入")
	if in.Submitted() {
		submit()
	}

	ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
		cancelBtn := modalSecondaryBtn(c, pal, "取消", "取消重命名")
		if cancelBtn.Clicked() {
			p.fileModalOpen = false
		}
		okBtn := modalPrimaryBtn(c, pal, "确认重命名", "确认重命名", false)
		if okBtn.Clicked() {
			submit()
		}
	})
}

func (p *Panel) renderModalDeleteBody(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	target := p.fileModalTarget
	ui.Text(c, "删除确认").FontSize(14.5).FontWeight(650).TextColor(pal.Ink)
	kindDesc := "文件"
	if target.IsDir {
		kindDesc = "文件夹及其全部内容"
	}
	ui.Text(c, fmt.Sprintf("确定要删除%s「%s」吗？此操作无法撤销。", kindDesc, target.Name)).
		FontSize(12.5).
		LineHeight(1.5).
		TextColor(pal.Muted).
		Wrap()

	ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
		cancelBtn := modalSecondaryBtn(c, pal, "取消", "取消删除")
		if cancelBtn.Clicked() {
			p.fileModalOpen = false
		}
		delBtn := modalPrimaryBtn(c, pal, "确认删除", "确认删除", true)
		if delBtn.Clicked() {
			p.fileModalOpen = false
			p.deleteWorkspaceEntry(snap, target, svc)
		}
	})
}

func modalSecondaryBtn(c *ui.Context, pal theme.Palette, text, label string) ui.Element {
	btn := ui.ButtonBase(c).
		Height(30).
		Padding(0, 12).
		Radius(7).
		Background(pal.CardBg).
		Border(1, pal.Border).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Hovered() {
		btn.Background(pal.CardHover)
	}
	btn.Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(pal.Ink).NoWrap()
	})
	return btn
}

func modalPrimaryBtn(c *ui.Context, pal theme.Palette, text, label string, danger bool) ui.Element {
	bg := pal.Orange
	if danger {
		bg = pal.Red
	}
	btn := ui.ButtonBase(c).
		Height(30).
		Padding(0, 14).
		Radius(7).
		Background(bg).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label)
	btn.Children(func() {
		ui.Text(c, text).FontSize(12).FontWeight(620).TextColor(ui.Hex("#FFFFFF")).NoWrap()
	})
	return btn
}

func (p *Panel) createWorkspaceFileWithContent(snap panelSnapshot, fullPath, initialContent string, svc ui.Services) {
	p.codeForceReload = true
	p.mu.Lock()
	p.fileContentCache[fullPath] = initialContent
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
	p.selectedTreePath = fullPath
	p.store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = fullPath
		st.Sidecar.SelectedFileContent = initialContent
		st.Sidecar.Error = ""
	})
	p.OpenTab(SidecarFileTab(fullPath))
	if !p.canWriteFile() {
		p.store.PushToast("已创建本地草稿: "+pathBase(fullPath), state.ToastInfo, 2500*time.Millisecond)
		return
	}

	reqID := p.fileSaveSeq.Add(1)
	writeFn := p.writeFileFn
	p.mu.Lock()
	p.codeSaving = true
	p.fileMutating = true
	p.mu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		var err error
		if writeFn != nil {
			err = writeFn(ctx, fullPath, initialContent, snap.sessionID, snap.connectionID)
		} else {
			err = p.client.WriteFile(ctx, fullPath, initialContent, snap.sessionID, snap.connectionID)
		}
		if p.fileSaveSeq.Load() != reqID {
			return
		}
		p.mu.Lock()
		p.codeSaving = false
		p.fileMutating = false
		if err == nil {
			p.codeSavedPath = fullPath
			p.codeSavedContent = initialContent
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

func (p *Panel) createWorkspaceDirectory(snap panelSnapshot, parentDir, name string, svc ui.Services) {
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法新建文件夹", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	if parentDir == "" {
		parentDir = snap.workspace
	}
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.client.CreateDirectory(ctx, parentDir, name, snap.connectionID)
		p.mu.Lock()
		p.fileMutating = false
		if err == nil {
			p.loadedFilesFor = ""
		}
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("新建文件夹失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.Update(func(st *state.State) {
				st.Sidecar.Error = ""
			})
			label := name
			if res.Path != "" {
				label = pathBase(res.Path)
			}
			p.store.PushToast("已新建文件夹: "+label, state.ToastSuccess, 2500*time.Millisecond)
			p.fetchFileTree(snap, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Panel) renameWorkspaceEntry(snap panelSnapshot, entry api.FileTreeEntry, newName string, svc ui.Services) {
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法重命名", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	oldFull := resolveFullPath(snap.workspace, entry.Path)
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.client.RenameFile(ctx, oldFull, newName, snap.sessionID, snap.connectionID)
		p.mu.Lock()
		p.fileMutating = false
		if err == nil {
			p.loadedFilesFor = ""
			p.loadedChangesFor = ""
			if cached, ok := p.fileContentCache[entry.Path]; ok {
				delete(p.fileContentCache, entry.Path)
				if res.Path != "" {
					p.fileContentCache[res.Path] = cached
				}
			}
		}
		p.mu.Unlock()

		if err != nil {
			p.store.PushToast("重命名失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			newPath := res.Path
			if newPath == "" {
				newPath = joinChildPath(pathDir(oldFull), newName)
			}
			oldTab := SidecarFileTab(entry.Path)
			newTab := SidecarFileTab(newPath)
			p.store.Update(func(st *state.State) {
				if sameNormalizedPath(st.Sidecar.SelectedFilePath, entry.Path) || sameNormalizedPath(st.Sidecar.SelectedFilePath, oldFull) {
					st.Sidecar.SelectedFilePath = newPath
				}
				for i, t := range st.Sidecar.OpenTabs {
					if t == oldTab || t == SidecarFileTab(oldFull) {
						st.Sidecar.OpenTabs[i] = newTab
					}
				}
				if st.Sidecar.Tab == oldTab || st.Sidecar.Tab == SidecarFileTab(oldFull) {
					st.Sidecar.Tab = newTab
				}
			})
			displayName := res.Name
			if displayName == "" {
				displayName = newName
			}
			p.store.PushToast("已重命名为: "+displayName, state.ToastSuccess, 2500*time.Millisecond)
			p.fetchFileTree(snap, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Panel) deleteWorkspaceEntry(snap panelSnapshot, entry api.FileTreeEntry, svc ui.Services) {
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法删除文件", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	fullPath := resolveFullPath(snap.workspace, entry.Path)
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		_, err := p.client.DeleteFile(ctx, fullPath, snap.sessionID, snap.connectionID)
		p.mu.Lock()
		p.fileMutating = false
		if err == nil {
			p.loadedFilesFor = ""
			p.loadedChangesFor = ""
			delete(p.fileContentCache, entry.Path)
			delete(p.fileContentCache, fullPath)
			delete(p.fileRequested, entry.Path)
			delete(p.fileRequested, fullPath)
			delete(p.imageCache, entry.Path)
			delete(p.imageCache, fullPath)
		}
		p.mu.Unlock()

		if err != nil {
			p.store.PushToast("删除失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.CloseSidecarTab(SidecarFileTab(entry.Path))
			if fullPath != entry.Path {
				p.store.CloseSidecarTab(SidecarFileTab(fullPath))
			}
			p.store.Update(func(st *state.State) {
				if sameNormalizedPath(st.Sidecar.SelectedFilePath, entry.Path) || sameNormalizedPath(st.Sidecar.SelectedFilePath, fullPath) {
					st.Sidecar.SelectedFilePath = ""
					st.Sidecar.SelectedFileContent = ""
				}
			})
			p.store.PushToast("已删除: "+entry.Name, state.ToastSuccess, 2500*time.Millisecond)
			p.fetchFileTree(snap, svc)
		}
		svc.Invalidate()
	}()
}

func (p *Panel) triggerUploadFilesDialog(snap panelSnapshot, targetDir string, svc ui.Services) {
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法上传文件", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	pickFn := p.pickUploadFilesFn
	if pickFn == nil {
		pickFn = defaultPickUploadFiles
	}
	go func() {
		files, err := pickFn()
		if err != nil {
			p.store.PushToast("选择上传文件失败: "+err.Error(), state.ToastWarning, 3200*time.Millisecond)
			svc.Invalidate()
			return
		}
		if len(files) == 0 {
			return
		}
		p.uploadPickedFiles(snap, targetDir, files, svc)
	}()
}

func (p *Panel) uploadDroppedLocalPaths(snap panelSnapshot, targetDir string, paths []string, svc ui.Services) {
	if len(paths) == 0 {
		return
	}
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法上传拖入文件", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	go func() {
		files, err := readLocalUploadPaths(paths)
		if err != nil {
			p.store.PushToast("读取拖入文件失败: "+err.Error(), state.ToastError, 3200*time.Millisecond)
			svc.Invalidate()
			return
		}
		if len(files) == 0 {
			p.store.PushToast("未检测到可上传的文件（暂不支持直接拖入文件夹）", state.ToastWarning, 2500*time.Millisecond)
			svc.Invalidate()
			return
		}
		p.uploadPickedFiles(snap, targetDir, files, svc)
	}()
}

func (p *Panel) uploadPickedFiles(snap panelSnapshot, targetDir string, files []pickedUploadFile, svc ui.Services) {
	if len(files) == 0 {
		return
	}
	if targetDir == "" {
		targetDir = snap.workspace
	}
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	svc.Invalidate()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	okCount := 0
	var lastErr error
	for _, f := range files {
		if _, err := p.client.UploadWorkspaceFile(ctx, targetDir, f.Name, f.Data, snap.sessionID, snap.connectionID, false); err != nil {
			lastErr = err
			continue
		}
		okCount++
	}

	p.mu.Lock()
	p.fileMutating = false
	if okCount > 0 {
		p.loadedFilesFor = ""
	}
	p.mu.Unlock()

	switch {
	case okCount == 0 && lastErr != nil:
		p.store.PushToast("上传文件失败: "+lastErr.Error(), state.ToastError, 3500*time.Millisecond)
	case okCount == 1:
		p.store.PushToast("已上传文件: "+files[0].Name, state.ToastSuccess, 2500*time.Millisecond)
		p.fetchFileTree(snap, svc)
	default:
		p.store.PushToast(fmt.Sprintf("已上传 %d 个文件", okCount), state.ToastSuccess, 2500*time.Millisecond)
		p.fetchFileTree(snap, svc)
	}
	svc.Invalidate()
}

func (p *Panel) stageCopyFilesToClipboard(snap panelSnapshot, paths []string, svc ui.Services) {
	if len(paths) == 0 {
		return
	}
	if !p.canFetch() {
		svc.WriteClipboard(strings.Join(paths, "\n"))
		p.store.PushToast("已复制文件路径到剪贴板", state.ToastInfo, 2200*time.Millisecond)
		return
	}
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.client.StageFiles(ctx, paths, snap.sessionID, snap.connectionID, true)
		p.mu.Lock()
		p.fileMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("复制文件失败: "+err.Error(), state.ToastError, 3200*time.Millisecond)
		} else if res.ClipboardSet {
			p.store.PushToast(fmt.Sprintf("已复制 %d 个文件到系统剪贴板，可直接 Ctrl+V 粘贴", len(res.LocalPaths)), state.ToastSuccess, 3000*time.Millisecond)
		} else {
			p.store.PushToast("文件已暂存到本地", state.ToastInfo, 2500*time.Millisecond)
		}
		svc.Invalidate()
	}()
}

func (p *Panel) downloadWorkspaceFile(snap panelSnapshot, filePath string, svc ui.Services) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	name := pathBase(fullPath)
	if name == "" {
		name = "download.bin"
	}
	saveFn := p.saveDownloadFileFn
	if saveFn == nil {
		saveFn = defaultSaveDownloadFile
	}
	go func() {
		var raw []byte
		var err error
		if p.canFetch() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			raw, _, err = p.client.ReadFileBytes(ctx, fullPath, snap.sessionID, snap.connectionID, 50*1024*1024)
			cancel()
		} else if cached, ok := p.cachedFileContent(filePath); ok {
			raw = []byte(cached)
		} else {
			raw, err = os.ReadFile(fullPath)
		}
		if err != nil {
			p.store.PushToast("下载文件失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
			svc.Invalidate()
			return
		}
		saved, savedPath, saveErr := saveFn("保存文件", name, raw)
		if saveErr != nil {
			p.store.PushToast("保存文件失败: "+saveErr.Error(), state.ToastError, 3500*time.Millisecond)
		} else if saved {
			p.store.PushToast("已保存到: "+pathBase(savedPath), state.ToastSuccess, 2800*time.Millisecond)
		}
		svc.Invalidate()
	}()
}

func (p *Panel) openFileViaSystemAPI(snap panelSnapshot, fullPath, action string) {
	fullPath = strings.TrimSpace(fullPath)
	if fullPath == "" {
		return
	}
	if p.openPathFn != nil {
		if err := p.openPathFn(fullPath); err != nil {
			p.store.PushToast("无法打开文件: "+err.Error(), state.ToastWarning, 3*time.Second)
		}
		return
	}
	if p.canFetch() {
		go func() {
			ctx, cancel := fetchCtx()
			defer cancel()
			if _, err := p.client.OpenSystemFile(ctx, fullPath, action, snap.sessionID, snap.connectionID); err != nil {
				p.openInDefaultAppForSnap(snap, fullPath)
			}
		}()
		return
	}
	p.openInDefaultAppForSnap(snap, fullPath)
}

func (p *Panel) openWorkspaceRootInExplorer(snap panelSnapshot, dirPath string) {
	dirPath = strings.TrimSpace(dirPath)
	if dirPath == "" {
		return
	}
	if p.openPathFn != nil {
		if err := p.openPathFn(dirPath); err != nil {
			p.store.PushToast("无法打开目录: "+err.Error(), state.ToastWarning, 3*time.Second)
		}
		return
	}
	if p.canFetch() {
		go func() {
			ctx, cancel := fetchCtx()
			defer cancel()
			if _, err := p.client.OpenSystemFile(ctx, dirPath, "open", snap.sessionID, snap.connectionID); err != nil {
				p.openInDefaultAppForSnap(snap, dirPath)
			}
		}()
		return
	}
	p.openInDefaultAppForSnap(snap, dirPath)
}

// --- Workspace Content Search (finds lines in cached & local workspace text files) ---

func (p *Panel) runContentSearch(snap panelSnapshot, query string, svc ui.Services) {
	reqID := p.contentSearchSeq.Add(1)
	p.mu.Lock()
	p.contentSearchLoading = true
	p.contentSearchQuery = query
	cachedSnap := make(map[string]string, len(p.fileContentCache))
	for k, v := range p.fileContentCache {
		cachedSnap[k] = v
	}
	p.mu.Unlock()

	ws := strings.TrimSpace(snap.workspace)
	hideHidden := p.hideHiddenFiles

	go func() {
		results := searchWorkspaceContent(ws, query, hideHidden, cachedSnap, 80)
		if p.contentSearchSeq.Load() != reqID {
			return
		}
		p.mu.Lock()
		p.contentSearchLoading = false
		p.contentSearchResults = results
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func searchWorkspaceContent(workspace, query string, hideHidden bool, cached map[string]string, maxResults int) []fileContentMatch {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return nil
	}
	var out []fileContentMatch
	seenFiles := make(map[string]bool)

	scanText := func(filePath, text string) {
		norm := strings.ReplaceAll(filePath, `\`, "/")
		if seenFiles[norm] || looksBinary(text) {
			return
		}
		seenFiles[norm] = true
		rel := displayRelPath(workspace, filePath)
		if rel == "" {
			rel = pathBase(filePath)
		}
		name := pathBase(filePath)
		scanner := bufio.NewScanner(strings.NewReader(text))
		scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
		lineNo := 0
		for scanner.Scan() {
			lineNo++
			line := scanner.Text()
			if strings.Contains(strings.ToLower(line), needle) {
				snippet := strings.TrimSpace(line)
				if len([]rune(snippet)) > 120 {
					snippet = string([]rune(snippet)[:120]) + "…"
				}
				out = append(out, fileContentMatch{
					Path:    filePath,
					RelPath: rel,
					Name:    name,
					Line:    lineNo,
					Snippet: snippet,
				})
				if len(out) >= maxResults {
					return
				}
			}
		}
	}

	// 1. Search any already-cached open files first (works even for remote SSH workspaces!)
	for fp, body := range cached {
		if len(out) >= maxResults {
			return out
		}
		scanText(fp, body)
	}

	// 2. If workspace exists locally, walk text files safely (skipping .git, node_modules, binaries, >512KB).
	if workspace != "" {
		if info, err := os.Stat(workspace); err == nil && info.IsDir() {
			const maxFilesScanned = 600
			scanned := 0
			_ = filepath.WalkDir(workspace, func(cur string, d fs.DirEntry, err error) error {
				if err != nil || len(out) >= maxResults || scanned >= maxFilesScanned {
					return nil
				}
				name := d.Name()
				if d.IsDir() {
					if cur != workspace {
						switch name {
						case ".git", "node_modules", "dist", "build", "target", ".next", ".venv", "__pycache__", "vendor":
							return filepath.SkipDir
						}
						if hideHidden && isHiddenEntryName(name) {
							return filepath.SkipDir
						}
					}
					return nil
				}
				if hideHidden && isHiddenEntryName(name) {
					return nil
				}
				if isKnownBinaryFile(name) || isImageFile(name) {
					return nil
				}
				if _, isHeavy := plugins_host.IsHeavyWebFile(name); isHeavy && !strings.HasSuffix(strings.ToLower(name), ".html") && !strings.HasSuffix(strings.ToLower(name), ".htm") {
					return nil
				}
				fi, statErr := d.Info()
				if statErr != nil || fi.Size() <= 0 || fi.Size() > 512*1024 {
					return nil
				}
				scanned++
				raw, rErr := os.ReadFile(cur)
				if rErr != nil || bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
					return nil
				}
				scanText(cur, string(raw))
				return nil
			})
		}
	}
	return out
}

func (p *Panel) renderContentSearchResults(c *ui.Context, pal theme.Palette, query string) {
	p.mu.Lock()
	loading := p.contentSearchLoading
	results := append([]fileContentMatch(nil), p.contentSearchResults...)
	p.mu.Unlock()

	if loading && len(results) == 0 {
		ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Children(func() {
			theme.LiveSpinner(c, pal, 20)
			ui.Text(c, "正在检索文件内容...").FontSize(12.5).TextColor(pal.Muted)
		})
		return
	}
	if len(results) == 0 {
		ui.Column(c).Grow(1).FillWidth().Center().Padding(20, 16).Gap(8).Children(func() {
			if svg := theme.Icon("search"); svg != nil {
				ui.Icon(c, svg).FontSize(22).TextColor(pal.Subtle)
			}
			ui.Text(c, fmt.Sprintf("未在文本文件中找到 “%s”", query)).FontSize(12.5).TextColor(pal.Muted)
		})
		return
	}

	ui.Scroll(c).Key("sidecar-content-search-scroll").Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(6, 6).Gap(4).Children(func() {
			ui.Text(c, fmt.Sprintf("找到 %d 处内容匹配", len(results))).
				FontSize(11).
				FontWeight(600).
				TextColor(pal.Subtle).
				Padding(2, 6)

			for idx, m := range results {
				match := m
				card := ui.Column(c).
					Key(fmt.Sprintf("csearch-%d-%s-%d", idx, match.Path, match.Line)).
					FillWidth().
					Padding(6, 8).
					Gap(3).
					Radius(7).
					Background(pal.CardBg).
					Border(1, pal.Border).
					Cursor(ui.CursorPointer).
					Label(fmt.Sprintf("%s:%d", match.Name, match.Line))
				if card.Hovered() {
					card.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
				card.Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						if svg := theme.Icon("file-code"); svg != nil {
							ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Blue).Shrink(0)
						}
						ui.Text(c, match.Name).FontSize(12).FontWeight(600).TextColor(pal.Ink).SingleLine().Ellipsis("…").Shrink(1)
						ui.Box(c).Padding(1, 5).Radius(4).Background(pal.OrangeSoft).Shrink(0).Children(func() {
							ui.Text(c, fmt.Sprintf("L%d", match.Line)).Font("monospace").FontSize(10).FontWeight(650).TextColor(pal.Orange).NoWrap()
						})
						if dir := pathDir(match.RelPath); dir != "" {
							ui.Text(c, dir).FontSize(10.5).TextColor(pal.Subtle).SingleLine().TruncateStart().Grow(1)
						}
					})
					ui.Text(c, match.Snippet).
						Font("monospace").
						FontSize(11).
						TextColor(pal.Muted).
						SingleLine().
						Ellipsis("…")
				})
				if card.Clicked() {
					p.OpenFileAtLine(match.Path, match.Line, match.Line)
				}
			}
		})
	})
}
