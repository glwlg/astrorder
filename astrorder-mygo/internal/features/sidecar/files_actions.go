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
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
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

func sidecarMenuShadow(pal theme.Palette) style.Color {
	if pal.Dark {
		return style.RGBA(0, 0, 0, 0.52)
	}
	return style.RGBA(18, 19, 24, 0.16)
}

func applySidecarMenuStyle(m *ui.Menu, pal theme.Palette) {
	shadow := sidecarMenuShadow(pal)
	m.Style(
		style.Background(pal.CardBg),
		style.BorderWidth(1),
		style.BorderColor(pal.BorderStrong),
		style.Radius(10),
		style.Padding(4),
		style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -4, Color: shadow}),
	)
	m.ItemStyle(
		style.Padding(6, 10),
		style.Radius(6),
		style.FontSize(12.5),
	)
}

func sidecarPopoverMenuButtonOptions(pal theme.Palette) ui.PopoverMenuButtonOptions {
	shadow := sidecarMenuShadow(pal)
	return ui.PopoverMenuButtonOptions{
		Placement: ui.Placement{Side: ui.SideBottom, Align: style.End},
		Panel: style.Of(
			style.Background(pal.CardBg),
			style.BorderWidth(1),
			style.BorderColor(pal.BorderStrong),
			style.Radius(10),
			style.Padding(4),
			style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -4, Color: shadow}),
		),
		Item: style.Of(
			style.Padding(6, 10),
			style.Radius(6),
			style.FontSize(12.5),
		),
	}
}

// --- Workspace Header, Breadcrumb & Toolbar (FileTreeViewer.tsx 1:1) ---

func (p *Panel) renderFileExplorerHeader(pal theme.Palette, snap panelSnapshot) {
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
	ui.Row().
		Key("sidecar-file-explorer-header").
		Style(style.Width(style.Fill), style.Height(36), style.Padding(0, 8), style.Gap(3), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Workspace breadcrumb / root indicator
			ui.Row().
				Style(style.Grow(1), style.MinWidth(0), style.Gap(5), style.Align(style.Center)).
				Tooltip(rootFull).
				Children(func() {
					if svg := theme.Icon("folder-open"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(13.5), style.TextColor(pal.Amber), style.NoShrink(true))
					}
					crumbText := rootLabel
					if p.selectedTreePath != "" {
						if rel := displayRelPath(snap.workspace, p.selectedTreePath); rel != "" && rel != p.selectedTreePath {
							if dir := pathDir(rel); dir != "" {
								crumbText = rootLabel + " / " + dir
							}
						}
					}
					ui.Text(crumbText).
						Style(style.FontSize(12), style.FontWeight(620), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				})

			if mutating {
				theme.LiveSpinner(pal, 13)
			}

			// 新建文件 (toggles existing inline bar for seamless keyboard & test compatibility)
			newFileOpen := p.newFileOpenSig().Peek()
			newFileBtn := iconKeycapSized(pal, "plus", "新建文件", "在工作区新建文件", newFileOpen, 24)
			newFileBtn.OnClick(func() {
				next := !p.newFileOpenSig().Peek()
				p.newFileOpenSig().Set(next)
				if !next {
					p.newFilePathSig().Set("")
				}
			})

			// 新建文件夹 (POST /api/v1/files/mkdir)
			newDirBtn := iconKeycapSized(pal, "folder", "新建文件夹", "新建文件夹", false, 24)
			newDirBtn.OnClick(func() {
				p.openNewFolderModal(snap, p.defaultParentDir(snap))
			})

			// 上传文件 (POST /api/v1/files/upload via native file picker)
			uploadBtn := ui.ButtonBase().
				Key("sidecar-file-upload-btn").
				Style(
					style.Width(24), style.Height(24),
					style.Align(style.Center), style.Justify(style.Center), style.Radius(7),
					style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border),
					style.Hover(style.Background(pal.CardHover)),
					style.Cursor(style.CursorPointer), style.NoShrink(true),
				).
				Label("上传文件").
				Tooltip("上传文件到当前目录（也支持直接拖入文件）")

			uploadBtn.Children(func() {
				if svg := theme.Icon("arrow-down"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.Muted), style.Rotate(180))
				}
			})
			uploadBtn.OnClick(func() {
				p.triggerUploadFilesDialog(snap, p.defaultParentDir(snap))
			})

			// 展开/折叠全部目录
			expandLabel := "展开全部"
			expandTip := "展开全部已加载目录"
			expandIcon := "chevron-down"
			if p.allDirsExpanded {
				expandLabel = "折叠全部"
				expandTip = "折叠全部目录"
				expandIcon = "chevron-up"
			}
			expandBtn := iconKeycapSized(pal, expandIcon, expandLabel, expandTip, p.allDirsExpanded, 24)
			expandBtn.OnClick(func() {
				p.toggleExpandAllDirs(snap.sidecar.FileTree.Items)
			})

			// 显示/隐藏隐藏文件 (dotfiles)
			hideLabel := "隐藏文件"
			hideTip := "当前显示隐藏文件（点击隐藏以 . 开头的文件）"
			if p.hideHiddenFiles {
				hideTip = "当前已隐藏点文件（点击显示隐藏文件）"
			}
			hideBtn := iconKeycapSized(pal, "eye", hideLabel, hideTip, !p.hideHiddenFiles, 24)
			hideBtn.OnClick(func() {
				p.hideHiddenFiles = !p.hideHiddenFiles
				p.localRev().Bump()
				if p.canFetch() {
					p.fetchFileTree(snap)
				}
			})

			// 在系统文件管理器中打开根目录
			if rootFull != "" {
				openRootBtn := iconKeycapSized(pal, "external-link", "在文件管理器中打开根目录", "在系统文件管理器中打开工作区目录", false, 24)
				openRootBtn.OnClick(func() {
					p.openWorkspaceRootInExplorer(snap, rootFull)
				})
			}

			// 刷新文件列表
			refreshBtn := iconKeycapSized(pal, "refresh", "刷新文件列表", "刷新工作区文件树", false, 24)
			refreshBtn.OnClick(func() {
				if p.canFetch() {
					p.fetchFileTree(snap)
					p.fetchGitStatusSilent(snap)
				}
			})
		})
}

func (p *Panel) renderFileSearchModeToggle(pal theme.Palette) {
	mode := p.effectiveFileSearchMode()
	ui.Row().
		Key("sidecar-file-search-mode").
		Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true)).
		Children(func() {
			for _, opt := range []struct {
				val   string
				label string
				tip   string
			}{
				{"name", "文件名", "按文件名和路径筛选搜索"},
				{"content", "内容", "按文件内容搜索并跳转到匹配行"},
			} {
				optVal := opt.val
				active := mode == optVal
				col := pal.Muted
				weight := 500
				btnAttrs := []style.Attr{
					style.Height(22), style.Padding(0, 7), style.Radius(5),
					style.Align(style.Center), style.Justify(style.Center),
					style.Cursor(style.CursorPointer), style.NoShrink(true),
				}
				if active {
					btnAttrs = append(btnAttrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
					col = pal.Ink
					weight = 620
				} else {
					btnAttrs = append(btnAttrs, style.Hover(style.Background(pal.CardHover)))
				}
				btn := ui.ButtonBase().
					Key("sidecar-search-mode-" + optVal).
					Style(btnAttrs...).
					Label(opt.label).
					Tooltip(opt.tip).
					Checked(active)

				btn.Children(func() {
					ui.Text(opt.label).Style(style.FontSize(11), style.FontWeight(style.Weight(weight)), style.TextColor(col), style.NoWrap(true))
				})
				btn.OnClick(func() {
					if p.effectiveFileSearchMode() != optVal {
						p.fileSearchMode = optVal
						p.lastFileQuery = "" // force re-run search for new mode
						p.localRev().Bump()
					}
				})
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
		p.localRev().Bump()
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
	p.localRev().Bump()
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
		p.localRev().Notify()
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

func gitStatusBadgeStyle(status string, pal theme.Palette) (label string, fg, bg style.Color) {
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

func (p *Panel) fetchGitStatusSilent(snap panelSnapshot) {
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
		p.localRev().Notify()
	}()
}

// --- Row Context Menu & Actions (FileTreeViewer.tsx 1:1) ---

func (p *Panel) buildFileEntryMenu(
	m *ui.Menu,
	snap panelSnapshot,
	entry api.FileTreeEntry,
	expanded bool,
	c *ui.Context,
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
		m.Item(toggleLbl).OnClick(func() {
			nextExpanded := !expanded
			p.expandedDirs[entry.Path] = nextExpanded
			p.localRev().Bump()
			if nextExpanded && entry.Children == nil && p.canFetch() {
				p.fetchSubdir(snap, entry.Path)
			}
		})
		m.Item("在此新建文件").OnClick(func() {
			p.openNewFileModal(snap, fullPath)
		})
		m.Item("在此新建文件夹").OnClick(func() {
			p.openNewFolderModal(snap, fullPath)
		})
		m.Item("上传文件到此目录").OnClick(func() {
			p.triggerUploadFilesDialog(snap, fullPath)
		})
		m.Separator()
		m.Item("引用目录到对话").OnClick(func() {
			p.quoteFilePathToComposer(snap, fullPath)
		})
		if snap.connectionID == "" || snap.connectionID == "local" {
			m.Item("在文件管理器中打开").OnClick(func() {
				p.openWorkspaceRootInExplorer(snap, fullPath)
			})
		}
		m.Separator()
		m.Item("复制全路径").OnClick(func() {
			writeClipboard(c, fullPath)
			p.store.PushToast("全路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
		})
		m.Item("复制相对路径").OnClick(func() {
			writeClipboard(c, relPath)
			p.store.PushToast("相对路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
		})
		m.Item("复制文件夹名").OnClick(func() {
			writeClipboard(c, entry.Name)
			p.store.PushToast("已复制名称: "+entry.Name, state.ToastSuccess, 2*time.Second)
		})
		m.Separator()
		m.Item("重命名").OnClick(func() {
			p.openRenameModal(snap, entry)
		})
		m.Item("删除文件夹").Danger().OnClick(func() {
			p.openDeleteModal(snap, entry)
		})
		return
	}

	// File menu items
	m.Item("打开预览").OnClick(func() {
		p.selectFile(snap, entry.Path)
	})

	// Contextual "打开方式" submenu for multi-viewer file types
	if p.hasAlternateViewers(entry.Path) {
		m.Submenu("打开方式", func(sub *ui.Menu) {
			p.buildOpenWithSubmenu(sub, snap, entry)
		})
	}

	// Direct DBX shortcut for SQL files
	if isSQLFile(entry.Path) && p.store.IsPluginEnabled("dbx-viewer") {
		m.Item("在 DBX 数据库中打开").OnClick(func() {
			p.openSQLFileInDBX(snap, entry.Path)
		})
	}

	m.Separator()
	m.Item("引用到对话").OnClick(func() {
		p.quoteFilePathToComposer(snap, fullPath)
	})
	m.Item("作为附件添加到对话").OnClick(func() {
		p.attachFileToComposer(snap, entry.Path)
	})
	m.Separator()
	m.Item("用系统默认应用打开").OnClick(func() {
		p.openFileViaSystemAPI(snap, fullPath, "open")
	})
	if snap.connectionID == "" || snap.connectionID == "local" {
		m.Item("在文件管理器中显示").OnClick(func() {
			p.revealInExplorer(snap, fullPath)
		})
	}
	m.Item("复制文件 (剪贴板)").Trailing("Ctrl+C").OnClick(func() {
		p.stageCopyFilesToClipboard(snap, []string{fullPath}, c)
	})
	m.Item("下载 / 另存为").OnClick(func() {
		p.downloadWorkspaceFile(snap, entry.Path)
	})
	m.Separator()
	m.Item("复制全路径").OnClick(func() {
		writeClipboard(c, fullPath)
		p.store.PushToast("全路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
	})
	m.Item("复制相对路径").OnClick(func() {
		writeClipboard(c, relPath)
		p.store.PushToast("相对路径已复制到剪贴板", state.ToastSuccess, 2*time.Second)
	})
	m.Item("复制文件名").OnClick(func() {
		writeClipboard(c, entry.Name)
		p.store.PushToast("已复制文件名: "+entry.Name, state.ToastSuccess, 2*time.Second)
	})
	m.Separator()
	m.Item("重命名").OnClick(func() {
		p.openRenameModal(snap, entry)
	})
	m.Item("删除").Danger().OnClick(func() {
		p.openDeleteModal(snap, entry)
	})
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

func (p *Panel) buildOpenWithSubmenu(sub *ui.Menu, snap panelSnapshot, entry api.FileTreeEntry) {
	fullPath := resolveFullPath(snap.workspace, entry.Path)
	switch {
	case isMarkdownFile(entry.Path):
		sub.Item("Markdown 阅读视图").OnClick(func() {
			p.openFileInMode(snap, entry.Path, "preview")
		})
		sub.Item("Markdown 分栏对照编辑").OnClick(func() {
			p.openFileInMode(snap, entry.Path, "split")
		})
		sub.Item("源码编辑器").OnClick(func() {
			p.openFileInMode(snap, entry.Path, "source")
		})
	case isNativeSheetFile(entry.Path):
		sub.Item("原生电子表格视图").OnClick(func() {
			p.setOfficeMode(entry.Path, officeModeSheet)
			p.store.Update(func(st *state.State) { st.Sidecar.SelectedFilePath = entry.Path })
			p.OpenTab(state.SidecarPreview)
		})
		sub.Item("Web 图表 / 透视视图").OnClick(func() {
			p.openSheetInWebView(snap, entry.Path)
		})
		sub.Item("源码编辑器").OnClick(func() {
			p.openFileAsSourceCode(snap, entry.Path)
		})
	case isMermaidFile(entry.Path), isSVGFile(entry.Path):
		sub.Item("图表 / 图形预览").OnClick(func() {
			p.openRichDiagramPreview(snap, entry.Path, "")
		})
		sub.Item("源码编辑器").OnClick(func() {
			p.openFileAsSourceCode(snap, entry.Path)
		})
	case isSQLFile(entry.Path):
		if p.store != nil && p.store.IsPluginEnabled("dbx-viewer") {
			sub.Item("DBX 数据库工作台").OnClick(func() {
				p.openSQLFileInDBX(snap, entry.Path)
			})
		}
		sub.Item("代码编辑器").OnClick(func() {
			p.openFileAsSourceCode(snap, entry.Path)
		})
	default:
		if spec, ok := plugins_host.ViewerSpecForFile(entry.Path, fullPath, snap.sessionID, snap.connectionID); ok {
			sub.Item("富媒体预览 (" + plugins_host.KindDisplayLabel(spec.Kind) + ")").OnClick(func() {
				p.setPreviewSpec(spec)
				p.store.Update(func(st *state.State) { st.Sidecar.SelectedFilePath = entry.Path })
				p.OpenTab(state.SidecarPreview)
			})
			if isTextInspectableHeavyKind(spec.Kind) {
				sub.Item("源码编辑器").OnClick(func() {
					p.openFileAsSourceCode(snap, entry.Path)
				})
			}
		}
	}
}

func (p *Panel) openFileInMode(snap panelSnapshot, filePath, mode string) {
	doc := p.ensureFileDoc(filePath)
	doc.mdMode.Set(mode)
	p.openFileAsSourceCode(snap, filePath)
}

func (p *Panel) openFileAsSourceCode(snap panelSnapshot, filePath string) {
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

func (p *Panel) openSQLFileInDBX(snap panelSnapshot, filePath string) {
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
			p.localRev().Notify()
			return
		}
		p.mu.Lock()
		p.fileContentCache[filePath] = content
		p.mu.Unlock()
		p.OpenDBXWithSQL(pathBase(filePath), content)
		p.localRev().Notify()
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

func (p *Panel) attachFileToComposer(snap panelSnapshot, filePath string) {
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
		p.localRev().Notify()
		return
	}

	p.store.PushToast("正在添加附件 "+name+"…", state.ToastInfo, 1800*time.Millisecond)
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		raw, ct, err := p.client.ReadFileBytes(ctx, fullPath, snap.sessionID, snap.connectionID, 20*1024*1024)
		if err != nil {
			p.store.PushToast("读取附件失败: "+err.Error(), state.ToastError, 3200*time.Millisecond)
			p.localRev().Notify()
			return
		}
		if strings.TrimSpace(ct) != "" {
			mediaType = ct
		}
		att, err := p.client.UploadAttachment(ctx, name, mediaType, raw)
		if err != nil {
			p.store.PushToast("上传附件失败: "+err.Error(), state.ToastError, 3200*time.Millisecond)
			p.localRev().Notify()
			return
		}
		p.appendComposerAttachment(att, raw)
		p.store.PushToast("已作为附件添加到对话: "+name, state.ToastSuccess, 2500*time.Millisecond)
		p.localRev().Notify()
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
	p.fileModalInputSig().Set("")
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) openNewFolderModal(snap panelSnapshot, parentDir string) {
	p.fileModalKind = "new-dir"
	p.fileModalParentDir = parentDir
	p.fileModalTarget = api.FileTreeEntry{}
	p.fileModalInputSig().Set("")
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) openRenameModal(snap panelSnapshot, entry api.FileTreeEntry) {
	p.fileModalKind = "rename"
	p.fileModalParentDir = pathDir(resolveFullPath(snap.workspace, entry.Path))
	p.fileModalTarget = entry
	p.fileModalInputSig().Set(entry.Name)
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) openDeleteModal(snap panelSnapshot, entry api.FileTreeEntry) {
	p.fileModalKind = "delete"
	p.fileModalParentDir = ""
	p.fileModalTarget = entry
	p.fileModalInputSig().Set("")
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) renderFileModals(_ *ui.Context) {
	// Consume async save-conflict modal triggers on the UI thread (never write signals from goroutines).
	ui.Watch(func() uint64 {
		return p.localRev().Sig().Get()
	}, func(_, _ uint64) {
		p.mu.Lock()
		pending := p.pendingSaveConflict
		var snap panelSnapshot
		if pending {
			p.pendingSaveConflict = false
			snap = p.saveConflictSnap
		}
		p.mu.Unlock()
		if pending {
			p.fileModalKind = "save-conflict"
			p.fileModalSnap = snap
			p.fileModalEpoch++
			p.fileModalOpenSig().Set(true)
			p.localRev().Bump()
		}
	})

	ui.DialogBase(p.fileModalOpenSig(), func(backdrop, panel ui.Element) {
		pal := theme.For(p.store.DarkSig().Peek())
		kind := p.fileModalKind
		snap := p.fileModalSnap

		backdrop.Style(style.Background(func() style.Color {
			return theme.For(p.store.DarkSig().Get()).OverlayBackdrop
		}))
		panel.Style(
			style.Width(356),
			style.Padding(18),
			style.Gap(12),
			style.Radius(12),
			style.Background(func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return theme.For(p.store.DarkSig().Get()).BorderStrong }),
		)

		switch kind {
		case "new-file":
			p.renderModalNewFileBody(pal, snap)
		case "new-dir":
			p.renderModalNewFolderBody(pal, snap)
		case "rename":
			p.renderModalRenameBody(pal, snap)
		case "delete":
			p.renderModalDeleteBody(pal, snap)
		case "save-conflict":
			p.renderModalSaveConflictBody(pal, snap)
		case "reload-confirm":
			p.renderModalReloadConfirmBody(pal, snap)
		case "git-discard":
			p.renderModalGitDiscardBody(pal, snap)
		case "wt-create":
			p.renderModalCreateWorktreeBody(pal, snap)
		case "wt-remove":
			p.renderModalRemoveWorktreeBody(pal, snap)
		}
	})
}

func (p *Panel) renderModalParentBadge(pal theme.Palette, snap panelSnapshot, parentDir string) {
	if strings.TrimSpace(parentDir) == "" {
		return
	}
	rel := displayRelPath(snap.workspace, parentDir)
	if rel == "" {
		rel = parentDir
	}
	ui.Row().
		Style(style.Width(style.Fill), style.Padding(5, 8), style.Gap(5), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center)).
		Children(func() {
			if svg := theme.Icon("folder"); svg != nil {
				ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.Amber), style.NoShrink(true))
			}
			ui.Text(rel).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Grow(1)).TruncateStart()
		})
}

func (p *Panel) renderModalNewFileBody(pal theme.Palette, snap panelSnapshot) {
	ui.Text("新建文件").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	p.renderModalParentBadge(pal, snap, p.fileModalParentDir)

	submit := func() {
		raw := strings.TrimSpace(p.fileModalInputSig().Peek())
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
		p.fileModalOpenSig().Set(false)
		p.fileModalInputSig().Set("")
		if p.fileModalParentDir != "" {
			p.expandedDirs[p.fileModalParentDir] = true
		}
		p.createWorkspaceFileWithContent(snap, fullPath, initial)
	}

	ui.TextInput(p.fileModalInputSig()).
		Placeholder("例如：notes.md 或 handler.go").
		OnSubmit(func() {
			submit()
		}).
		Key(p.fileModalEpoch).
		Style(style.Width(style.Fill)).
		AutoFocus().
		Label("新文件名称")

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消新建文件")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		okBtn := modalPrimaryBtn(pal, "创建并打开", "确认新建文件", false)
		okBtn.OnClick(func() {
			submit()
		})
	})
}

func (p *Panel) renderModalNewFolderBody(pal theme.Palette, snap panelSnapshot) {
	ui.Text("新建文件夹").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	p.renderModalParentBadge(pal, snap, p.fileModalParentDir)

	submit := func() {
		name := strings.TrimSpace(p.fileModalInputSig().Peek())
		if name == "" {
			p.store.PushToast("请输入文件夹名称", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			p.store.PushToast("文件夹名称不合法", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		parentDir := p.fileModalParentDir
		p.fileModalOpenSig().Set(false)
		p.fileModalInputSig().Set("")
		if parentDir != "" {
			p.expandedDirs[parentDir] = true
		}
		p.createWorkspaceDirectory(snap, parentDir, name)
	}

	ui.TextInput(p.fileModalInputSig()).
		Placeholder("例如：docs 或 components").
		OnSubmit(func() {
			submit()
		}).
		Key(p.fileModalEpoch).
		Style(style.Width(style.Fill)).
		AutoFocus().
		Label("文件夹名称")

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消新建文件夹")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		okBtn := modalPrimaryBtn(pal, "创建文件夹", "确认新建文件夹", false)
		okBtn.OnClick(func() {
			submit()
		})
	})
}

func (p *Panel) renderModalRenameBody(pal theme.Palette, snap panelSnapshot) {
	ui.Text("重命名").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	target := p.fileModalTarget

	submit := func() {
		nextName := strings.TrimSpace(p.fileModalInputSig().Peek())
		if nextName == "" || nextName == target.Name {
			p.fileModalOpenSig().Set(false)
			return
		}
		if strings.ContainsAny(nextName, `/\`) || nextName == "." || nextName == ".." {
			p.store.PushToast("名称不能包含路径分隔符", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		p.fileModalOpenSig().Set(false)
		p.renameWorkspaceEntry(snap, target, nextName)
	}

	ui.TextInput(p.fileModalInputSig()).
		Placeholder("输入新名称").
		OnSubmit(func() {
			submit()
		}).
		Key(p.fileModalEpoch).
		Style(style.Width(style.Fill)).
		AutoFocus().
		Label("重命名输入")

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消重命名")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		okBtn := modalPrimaryBtn(pal, "确认重命名", "确认重命名", false)
		okBtn.OnClick(func() {
			submit()
		})
	})
}

func (p *Panel) renderModalDeleteBody(pal theme.Palette, snap panelSnapshot) {
	target := p.fileModalTarget
	ui.Text("删除确认").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	kindDesc := "文件"
	if target.IsDir {
		kindDesc = "文件夹及其全部内容"
	}
	ui.Textf("确定要删除%s「%s」吗？此操作无法撤销。", kindDesc, target.Name).
		Style(style.FontSize(12.5), style.LineHeight(1.5), style.TextColor(pal.Muted))

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消删除")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		delBtn := modalPrimaryBtn(pal, "确认删除", "确认删除", true)
		delBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
			p.deleteWorkspaceEntry(snap, target)
		})
	})
}

func (p *Panel) openSaveConflictModal(snap panelSnapshot, filePath, content string) {
	p.mu.Lock()
	p.saveConflictSnap = snap
	p.saveConflictPath = filePath
	p.saveConflictContent = content
	p.pendingSaveConflict = true
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) openReloadConfirmModal(snap panelSnapshot, filePath string) {
	p.reloadConfirmPath = filePath
	p.fileModalKind = "reload-confirm"
	p.fileModalSnap = snap
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) renderModalSaveConflictBody(pal theme.Palette, snap panelSnapshot) {
	p.mu.Lock()
	targetPath := p.saveConflictPath
	pendingContent := p.saveConflictContent
	p.mu.Unlock()

	ui.Text("文件保存冲突").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	ui.Textf("「%s」在磁盘上已被外部工具或 Agent 修改。请选择保留本地编辑覆盖磁盘，或放弃本地修改重新加载最新版本。", pathBase(targetPath)).
		Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(pal.Muted))

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(6), style.Wrap(true)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消冲突处理")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		reloadBtn := modalSecondaryBtn(pal, "重新加载磁盘版本", "放弃本地未保存编辑并重新加载")
		reloadBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
			if doc := p.fileDocs[targetPath]; doc != nil {
				doc.forceReload = true
			}
			p.fetchFileContent(snap, targetPath)
		})
		overwriteBtn := modalPrimaryBtn(pal, "强制覆盖保存", "使用当前编辑器内容覆盖磁盘文件", true)
		overwriteBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
			p.saveFileContentWithOptions(snap, targetPath, pendingContent, true)
		})
	})
}

func (p *Panel) renderModalReloadConfirmBody(pal theme.Palette, snap panelSnapshot) {
	targetPath := p.reloadConfirmPath
	ui.Text("放弃未保存修改？").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	ui.Textf("「%s」存在未保存的编辑内容。重新加载将丢弃当前本地修改并恢复为磁盘版本。", pathBase(targetPath)).
		Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(pal.Muted))

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消重新加载")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		okBtn := modalPrimaryBtn(pal, "丢弃并重新加载", "确认丢弃未保存修改并重新加载", true)
		okBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
			if doc := p.fileDocs[targetPath]; doc != nil {
				doc.forceReload = true
			}
			p.fetchFileContent(snap, targetPath)
		})
	})
}

func modalSecondaryBtn(pal theme.Palette, text, label string) ui.Element {
	btn := ui.ButtonBase().
		Style(
			style.Height(30), style.Padding(0, 12), style.Radius(7),
			style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border),
			style.Hover(style.Background(pal.CardHover)),
			style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer),
		).
		Label(label)
	btn.Children(func() {
		ui.Text(text).Style(style.FontSize(12), style.TextColor(pal.Ink), style.NoWrap(true))
	})
	return btn
}

func modalPrimaryBtn(pal theme.Palette, text, label string, danger bool) ui.Element {
	bg := pal.Orange
	if danger {
		bg = pal.Red
	}
	btn := ui.ButtonBase().
		Style(style.Height(30), style.Padding(0, 14), style.Radius(7), style.Background(bg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
		Label(label)
	btn.Children(func() {
		ui.Text(text).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(style.Hex("#FFFFFF")), style.NoWrap(true))
	})
	return btn
}

func (p *Panel) createWorkspaceFileWithContent(snap panelSnapshot, fullPath, initialContent string) {
	p.codeForceReload = true
	p.mu.Lock()
	p.fileContentCache[fullPath] = initialContent
	p.fileRequested[fullPath] = true
	p.mu.Unlock()
	doc := p.ensureFileDoc(fullPath)
	doc.mdMode.Set("source")
	doc.forceReload = true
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
	p.fileMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		var err error
		if writeFn != nil {
			err = writeFn(ctx, fullPath, initialContent, snap.sessionID, snap.connectionID)
		} else {
			err = p.client.WriteFile(ctx, fullPath, initialContent, snap.sessionID, snap.connectionID)
		}
		p.mu.Lock()
		isLatest := p.fileSaveSeqByPath[fullPath] == reqID
		if isLatest {
			delete(p.codeSavingPaths, fullPath)
			p.codeSaving = len(p.codeSavingPaths) > 0
		}
		p.fileMutating = false
		if err == nil && isLatest {
			if p.pendingSavedDocs == nil {
				p.pendingSavedDocs = make(map[string]savedDocResult)
			}
			p.pendingSavedDocs[fullPath] = savedDocResult{content: initialContent, sha256: sha256HexString(initialContent)}
			p.codeSavedPath = fullPath
			p.codeSavedContent = initialContent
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

func (p *Panel) createWorkspaceDirectory(snap panelSnapshot, parentDir, name string) {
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
	p.localRev().Notify()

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
			p.fetchFileTree(snap)
		}
		p.localRev().Notify()
	}()
}

func matchPathOrDescendant(candidate, base string) (suffix string, matched bool) {
	normCand := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(candidate), `\`, "/"), "/")
	normBase := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(base), `\`, "/"), "/")
	if normCand == "" || normBase == "" {
		return "", false
	}
	if normCand == normBase {
		return "", true
	}
	if strings.HasPrefix(normCand, normBase+"/") {
		return strings.TrimPrefix(normCand, normBase), true
	}
	return "", false
}

func rewritePathPrefix(candidate, oldBase, newBase string) (string, bool) {
	suffix, ok := matchPathOrDescendant(candidate, oldBase)
	if !ok {
		return candidate, false
	}
	if suffix == "" {
		return newBase, true
	}
	if strings.Contains(newBase, `\`) && !strings.HasPrefix(newBase, "/") {
		return strings.TrimRight(newBase, `\`) + strings.ReplaceAll(suffix, "/", `\`), true
	}
	return strings.TrimRight(newBase, "/") + suffix, true
}

func (p *Panel) renameWorkspaceEntry(snap panelSnapshot, entry api.FileTreeEntry, newName string) {
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法重命名", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	oldFull := resolveFullPath(snap.workspace, entry.Path)
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.client.RenameFile(ctx, oldFull, newName, snap.sessionID, snap.connectionID)
		newPath := res.Path
		if err == nil && newPath == "" {
			newPath = joinChildPath(pathDir(oldFull), newName)
		}

		p.mu.Lock()
		p.fileMutating = false
		if err == nil {
			p.loadedFilesFor = ""
			p.loadedChangesFor = ""
			// Migrate content cache, mtime cache, and open docs for both single files and renamed directories.
			migrateStrMap := func(m map[string]string) {
				for k, v := range m {
					if nextK, ok := rewritePathPrefix(k, oldFull, newPath); ok {
						delete(m, k)
						m[nextK] = v
					} else if nextK, ok := rewritePathPrefix(k, entry.Path, newPath); ok {
						delete(m, k)
						m[nextK] = v
					}
				}
			}
			migrateStrMap(p.fileContentCache)
			for k, v := range p.fileMtimeCache {
				if nextK, ok := rewritePathPrefix(k, oldFull, newPath); ok {
					delete(p.fileMtimeCache, k)
					p.fileMtimeCache[nextK] = v
				} else if nextK, ok := rewritePathPrefix(k, entry.Path, newPath); ok {
					delete(p.fileMtimeCache, k)
					p.fileMtimeCache[nextK] = v
				}
			}
			for k, doc := range p.fileDocs {
				if nextK, ok := rewritePathPrefix(k, oldFull, newPath); ok {
					delete(p.fileDocs, k)
					if doc != nil {
						doc.path = nextK
						p.fileDocs[nextK] = doc
					}
				} else if nextK, ok := rewritePathPrefix(k, entry.Path, newPath); ok {
					delete(p.fileDocs, k)
					if doc != nil {
						doc.path = nextK
						p.fileDocs[nextK] = doc
					}
				}
			}
			if nextK, ok := rewritePathPrefix(p.codePath, oldFull, newPath); ok {
				p.codePath = nextK
			} else if nextK, ok := rewritePathPrefix(p.codePath, entry.Path, newPath); ok {
				p.codePath = nextK
			}
		}
		p.mu.Unlock()

		if err != nil {
			p.store.PushToast("重命名失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			rewriteTab := func(t state.SidecarTab) state.SidecarTab {
				fp, ok := SidecarFilePath(t)
				if !ok {
					return t
				}
				if nextFP, hit := rewritePathPrefix(fp, oldFull, newPath); hit {
					return SidecarFileTab(nextFP)
				}
				if nextFP, hit := rewritePathPrefix(fp, entry.Path, newPath); hit {
					return SidecarFileTab(nextFP)
				}
				return t
			}
			p.store.Update(func(st *state.State) {
				if nextSel, hit := rewritePathPrefix(st.Sidecar.SelectedFilePath, oldFull, newPath); hit {
					st.Sidecar.SelectedFilePath = nextSel
				} else if nextSel, hit := rewritePathPrefix(st.Sidecar.SelectedFilePath, entry.Path, newPath); hit {
					st.Sidecar.SelectedFilePath = nextSel
				}
				for i, t := range st.Sidecar.OpenTabs {
					st.Sidecar.OpenTabs[i] = rewriteTab(t)
				}
				st.Sidecar.Tab = rewriteTab(st.Sidecar.Tab)
			})
			displayName := res.Name
			if displayName == "" {
				displayName = newName
			}
			p.store.PushToast("已重命名为: "+displayName, state.ToastSuccess, 2500*time.Millisecond)
			p.fetchFileTree(snap)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) deleteWorkspaceEntry(snap panelSnapshot, entry api.FileTreeEntry) {
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法删除文件", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	fullPath := resolveFullPath(snap.workspace, entry.Path)
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		_, err := p.client.DeleteFile(ctx, fullPath, snap.sessionID, snap.connectionID)
		matchesDeleted := func(candidate string) bool {
			if _, ok := matchPathOrDescendant(candidate, fullPath); ok {
				return true
			}
			if _, ok := matchPathOrDescendant(candidate, entry.Path); ok {
				return true
			}
			return false
		}

		p.mu.Lock()
		p.fileMutating = false
		if err == nil {
			p.loadedFilesFor = ""
			p.loadedChangesFor = ""
			for k := range p.fileContentCache {
				if matchesDeleted(k) {
					delete(p.fileContentCache, k)
				}
			}
			for k := range p.fileMtimeCache {
				if matchesDeleted(k) {
					delete(p.fileMtimeCache, k)
				}
			}
			for k := range p.fileRequested {
				if matchesDeleted(k) {
					delete(p.fileRequested, k)
				}
			}
			for k := range p.imageCache {
				if matchesDeleted(k) {
					delete(p.imageCache, k)
				}
			}
			for k := range p.imageRequested {
				if matchesDeleted(k) {
					delete(p.imageRequested, k)
				}
			}
			for k := range p.fileDocs {
				if matchesDeleted(k) {
					delete(p.fileDocs, k)
				}
			}
			if matchesDeleted(p.codePath) {
				p.codePath = ""
				p.codeState = nil
				p.codeOrigContent = ""
				p.codeLastStoreContent = ""
				p.codeBinary = false
			}
		}
		p.mu.Unlock()

		if err != nil {
			p.store.PushToast("删除失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			var toClose []state.SidecarTab
			p.store.Read(func(st *state.State) {
				for _, t := range st.Sidecar.OpenTabs {
					if fp, ok := SidecarFilePath(t); ok && matchesDeleted(fp) {
						toClose = append(toClose, t)
					}
				}
			})
			for _, t := range toClose {
				p.store.CloseSidecarTab(t)
			}
			p.store.CloseSidecarTab(SidecarFileTab(entry.Path))
			if fullPath != entry.Path {
				p.store.CloseSidecarTab(SidecarFileTab(fullPath))
			}
			p.store.Update(func(st *state.State) {
				if matchesDeleted(st.Sidecar.SelectedFilePath) {
					st.Sidecar.SelectedFilePath = ""
					st.Sidecar.SelectedFileContent = ""
				}
			})
			p.store.PushToast("已删除: "+entry.Name, state.ToastSuccess, 2500*time.Millisecond)
			p.fetchFileTree(snap)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) triggerUploadFilesDialog(snap panelSnapshot, targetDir string) {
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
			p.localRev().Notify()
			return
		}
		if len(files) == 0 {
			return
		}
		p.uploadPickedFiles(snap, targetDir, files)
	}()
}

func (p *Panel) uploadDroppedLocalPaths(snap panelSnapshot, targetDir string, paths []string) {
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
			p.localRev().Notify()
			return
		}
		if len(files) == 0 {
			p.store.PushToast("未检测到可上传的文件（暂不支持直接拖入文件夹）", state.ToastWarning, 2500*time.Millisecond)
			p.localRev().Notify()
			return
		}
		p.uploadPickedFiles(snap, targetDir, files)
	}()
}

func (p *Panel) uploadPickedFiles(snap panelSnapshot, targetDir string, files []pickedUploadFile) {
	if len(files) == 0 {
		return
	}
	if targetDir == "" {
		targetDir = snap.workspace
	}
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var uploadedNames []string
	failCount := 0
	var lastErr error
	for _, f := range files {
		if _, err := p.client.UploadWorkspaceFile(ctx, targetDir, f.Name, f.Data, snap.sessionID, snap.connectionID, false); err != nil {
			failCount++
			lastErr = err
			continue
		}
		uploadedNames = append(uploadedNames, f.Name)
	}
	okCount := len(uploadedNames)

	p.mu.Lock()
	p.fileMutating = false
	if okCount > 0 {
		p.loadedFilesFor = ""
	}
	p.mu.Unlock()

	switch {
	case okCount == 0 && lastErr != nil:
		p.store.PushToast("上传文件失败: "+lastErr.Error(), state.ToastError, 3500*time.Millisecond)
	case failCount > 0:
		p.store.PushToast(fmt.Sprintf("已上传 %d 个文件，%d 个失败: %v", okCount, failCount, lastErr), state.ToastWarning, 4000*time.Millisecond)
		p.fetchFileTree(snap)
	case okCount == 1:
		p.store.PushToast("已上传文件: "+uploadedNames[0], state.ToastSuccess, 2500*time.Millisecond)
		p.fetchFileTree(snap)
	default:
		p.store.PushToast(fmt.Sprintf("已上传 %d 个文件", okCount), state.ToastSuccess, 2500*time.Millisecond)
		p.fetchFileTree(snap)
	}
	p.localRev().Notify()
}

func (p *Panel) stageCopyFilesToClipboard(snap panelSnapshot, paths []string, c *ui.Context) {
	if len(paths) == 0 {
		return
	}
	if !p.canFetch() {
		writeClipboard(c, strings.Join(paths, "\n"))
		p.store.PushToast("已复制文件路径到剪贴板", state.ToastInfo, 2200*time.Millisecond)
		return
	}
	p.mu.Lock()
	p.fileMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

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
		p.localRev().Notify()
	}()
}

func (p *Panel) downloadWorkspaceFile(snap panelSnapshot, filePath string) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	name := pathBase(fullPath)
	if name == "" {
		name = "download.bin"
	}
	// In browser WASM, stream directly from /api/v1/files/raw?...&download=1 to avoid reading
	// large binaries into WASM linear memory (unless a custom test hook is installed).
	if runtime.GOOS == "js" && p.canFetch() && p.saveDownloadFileFn == nil {
		baseURL, token := p.client.Endpoint()
		dlURL := bridge.BuildRawFileDownloadURL(baseURL, fullPath, snap.sessionID, snap.connectionID, token)
		if err := bridge.TriggerBrowserDownloadURL(dlURL, name); err != nil {
			p.store.PushToast("下载文件失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.PushToast("已开始下载: "+name, state.ToastSuccess, 2500*time.Millisecond)
		}
		return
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
			return
		}
		saved, savedPath, saveErr := saveFn("保存文件", name, raw)
		if saveErr != nil {
			p.store.PushToast("保存文件失败: "+saveErr.Error(), state.ToastError, 3500*time.Millisecond)
		} else if saved {
			p.store.PushToast("已保存到: "+pathBase(savedPath), state.ToastSuccess, 2800*time.Millisecond)
		}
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

func (p *Panel) runContentSearch(snap panelSnapshot, query string) {
	reqID := p.contentSearchSeq.Add(1)
	p.mu.Lock()
	p.contentSearchLoading = true
	p.contentSearchQuery = query
	cachedSnap := make(map[string]string, len(p.fileContentCache))
	for k, v := range p.fileContentCache {
		cachedSnap[k] = v
	}
	p.mu.Unlock()
	p.localRev().Notify()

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
		p.localRev().Notify()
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

func (p *Panel) renderContentSearchResults(pal theme.Palette, query string) {
	p.mu.Lock()
	loading := p.contentSearchLoading
	results := append([]fileContentMatch(nil), p.contentSearchResults...)
	p.mu.Unlock()

	if loading && len(results) == 0 {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			theme.LiveSpinner(pal, 20)
			ui.Text("正在检索文件内容...").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
		})
		return
	}
	if len(results) == 0 {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(20, 16), style.Gap(8)).Children(func() {
			if svg := theme.Icon("search"); svg != nil {
				ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Subtle))
			}
			ui.Textf("未在文本文件中找到 “%s”", query).Style(style.FontSize(12.5), style.TextColor(pal.Muted))
		})
		return
	}

	ui.ScrollView().Key("sidecar-content-search-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(6, 6), style.Gap(4)).Children(func() {
			ui.Textf("找到 %d 处内容匹配", len(results)).
				Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Subtle), style.Padding(2, 6))

			for idx, m := range results {
				match := m
				card := ui.Column().
					Key(fmt.Sprintf("csearch-%d-%s-%d", idx, match.Path, match.Line)).
					Style(
						style.Width(style.Fill), style.Padding(6, 8), style.Gap(3), style.Radius(7),
						style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border),
						style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
						style.Cursor(style.CursorPointer),
					).
					Label(fmt.Sprintf("%s:%d", match.Name, match.Line))
				card.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						if svg := theme.Icon("file-code"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(pal.Blue), style.NoShrink(true))
						}
						ui.Text(match.Name).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
						ui.Box().Style(style.Padding(1, 5), style.Radius(4), style.Background(pal.OrangeSoft), style.NoShrink(true)).Children(func() {
							ui.Textf("L%d", match.Line).Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(650), style.TextColor(pal.Orange), style.NoWrap(true))
						})
						if dir := pathDir(match.RelPath); dir != "" {
							ui.Text(dir).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Grow(1)).TruncateStart()
						}
					})
					ui.Text(match.Snippet).
						Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
				card.OnClick(func() {
					p.OpenFileAtLine(match.Path, match.Line, match.Line)
				})
			}
		})
	})
}
