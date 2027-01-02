package sidecar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	officeModeEmbed   = "office"
	officeModeSheet   = "sheet"
	officeModeWebView = "webview"
)

const (
	// InlinePreviewPrefix marks inline code/diagram previews staged via Store.Sidecar.SelectedFilePath
	// as "inline-preview:<kind>:<title>" with source stored in SelectedFileContent.
	InlinePreviewPrefix = "inline-preview:"
	// DBXSQLHandoffPrefix marks an inline SQL snippet handoff via SelectedFilePath ("dbx-sql:<title>")
	// with SQL text stored in SelectedFileContent.
	DBXSQLHandoffPrefix = "dbx-sql:"
)

// SetPluginHost attaches the shared Dynamic Plugin & Heavy Web Viewer Host.
// Passing nil is safe and clears the externally supplied host.
func (p *Panel) SetPluginHost(h *plugins_host.Host) {
	if p == nil {
		return
	}
	p.mu.Lock()
	prev := p.pluginHost
	wasActive := p.previewActive
	p.pluginHost = h
	if prev != nil && prev != h && wasActive {
		p.previewActive = false
	}
	p.mu.Unlock()
	if prev != nil && prev != h && wasActive {
		prev.Release()
	}
	p.localRev().Notify()
}

// SetOfficePreviewHost attaches the native OS Office IPreviewHandler host
// (Windows Microsoft Excel / Word / PowerPoint / WPS / PDF previewers).
func (p *Panel) SetOfficePreviewHost(h *bridge.OfficePreviewHost) {
	if p == nil {
		return
	}
	p.mu.Lock()
	prev := p.officeHost
	wasActive := p.officeActive
	p.officeHost = h
	if prev != nil && prev != h && wasActive {
		p.officeActive = false
	}
	p.mu.Unlock()
	if prev != nil && prev != h && wasActive {
		prev.Release()
	}
	p.localRev().Notify()
}

func (p *Panel) officePreviewAvailableFor(filePath string) (string, bool) {
	if p == nil || !bridge.IsOfficePreviewExt(filePath) {
		return "", false
	}
	p.mu.Lock()
	oh := p.officeHost
	p.mu.Unlock()
	if oh == nil || !oh.Supported() {
		return "", false
	}
	return bridge.HasOfficePreviewHandler(filePath)
}

func (p *Panel) effectiveOfficeMode(filePath string) string {
	clean := strings.TrimSpace(filePath)
	if clean == "" || strings.HasPrefix(clean, InlinePreviewPrefix) || strings.HasPrefix(clean, DBXSQLHandoffPrefix) {
		return officeModeWebView
	}
	p.mu.Lock()
	explicit := p.officePreviewMode[clean]
	forcedWeb := p.sheetForceWebView[clean]
	p.mu.Unlock()

	if explicit != "" {
		if explicit == officeModeEmbed {
			if _, ok := p.officePreviewAvailableFor(clean); ok {
				return officeModeEmbed
			}
		} else {
			return explicit
		}
	}
	if forcedWeb {
		return officeModeWebView
	}
	// On Windows with Microsoft Office / WPS Preview Handler registered, embed
	// local Office natively by default for .xlsx/.xls/.docx/.doc/.pptx/.ppt!
	// (.pdf defaults to WebView PdfViewer with 1-click switch to native PDF Preview Handler.)
	ext := strings.ToLower(pathExt(clean))
	if ext != ".pdf" {
		if _, ok := p.officePreviewAvailableFor(clean); ok {
			return officeModeEmbed
		}
	}
	if isNativeSheetFile(clean) {
		return officeModeSheet
	}
	return officeModeWebView
}

func (p *Panel) setOfficeMode(filePath, mode string) {
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return
	}
	p.mu.Lock()
	if p.officePreviewMode == nil {
		p.officePreviewMode = make(map[string]string)
	}
	p.officePreviewMode[clean] = mode
	if p.sheetForceWebView == nil {
		p.sheetForceWebView = make(map[string]bool)
	}
	if mode == officeModeWebView {
		p.sheetForceWebView[clean] = true
	} else {
		delete(p.sheetForceWebView, clean)
	}
	p.mu.Unlock()
	if mode != officeModeEmbed {
		p.releaseOfficePreviewIfActive()
	}
	if mode != officeModeWebView {
		p.releasePreviewIfActive()
	}
	p.localRev().Notify()
}

func officeAppOpenLabel(filePath string) string {
	switch strings.ToLower(pathExt(filePath)) {
	case ".xlsx", ".xls", ".csv", ".tsv":
		return "Excel 打开"
	case ".docx", ".doc":
		return "Word 打开"
	case ".pptx", ".ppt":
		return "PPT 打开"
	case ".pdf":
		return "PDF 打开"
	default:
		return "默认应用打开"
	}
}

const sidecarPreviewMinWidth float32 = 560

var dbxViewerSpec = plugins_host.ViewerSpec{
	Kind:      plugins_host.KindDBX,
	PluginID:  "dbx-viewer",
	Title:     "DBX 数据库工作台",
	Subtitle:  "/api/v1/plugins/dbx/",
	TargetURL: "/api/v1/plugins/dbx/",
}

// DBXViewerSpec returns the canonical plugins_host.ViewerSpec used by the live
// embedded Sidecar DBX workbench tab (/api/v1/plugins/dbx/).
func DBXViewerSpec() plugins_host.ViewerSpec {
	return dbxViewerSpec
}

func isWebEmbeddedTab(tab state.SidecarTab) bool {
	return tab == state.SidecarPreview || tab == SidecarDBX || tab == state.SidecarWebAI
}

// OpenPreview sets the active heavy preview spec and opens Sidecar on SidecarPreview.
func (p *Panel) OpenPreview(spec plugins_host.ViewerSpec) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.inlinePreviewKind = ""
	p.inlinePreviewTitle = ""
	p.inlinePreviewCode = ""
	p.previewShowHTMLSrc = false
	p.mu.Unlock()
	p.setPreviewSpec(spec)
	p.OpenTab(state.SidecarPreview)
}

func (p *Panel) activePreviewTabMeta(snap panelSnapshot) (title, tooltip, iconSVG string, ok bool) {
	if p == nil {
		return "", "", "", false
	}
	selPath := strings.TrimSpace(snap.sidecar.SelectedFilePath)
	if kind, inlineTitle, isInline := parseInlinePreviewPath(selPath); isInline {
		if inlineTitle == "" {
			inlineTitle = inlinePreviewDefaultTitle(kind)
		}
		return inlineTitle, inlineTitle, plugins_host.KindIconName(kind), true
	}
	p.mu.Lock()
	spec := p.previewSpec
	hasSpec := p.hasPreviewSpec
	p.mu.Unlock()
	if hasSpec && strings.TrimSpace(spec.Title) != "" {
		tip := strings.TrimSpace(spec.LocalPath)
		if tip == "" {
			tip = strings.TrimSpace(spec.Title)
		}
		icon := strings.TrimSpace(spec.IconName)
		if icon == "" {
			icon = plugins_host.KindIconName(spec.Kind)
		}
		return spec.Title, tip, icon, true
	}
	if selPath != "" && !strings.HasPrefix(selPath, DBXSQLHandoffPrefix) {
		if kind, heavy := plugins_host.IsHeavyWebFile(selPath); heavy {
			name := pathBase(selPath)
			if name == "" {
				name = selPath
			}
			return name, selPath, plugins_host.KindIconName(kind), true
		}
		if isNativeSheetFile(selPath) {
			name := pathBase(selPath)
			if name == "" {
				name = selPath
			}
			return name, selPath, "layout-dashboard", true
		}
	}
	return "", "", "", false
}

// renderPreviewHeaderActions mounts concise, context-sensitive actions right inside the
// single 40px Sidecar tab bar so embedded viewers need zero outer plugins_host wrapper bars.
func (p *Panel) renderPreviewHeaderActions(pal theme.Palette, snap panelSnapshot, c *ui.Context) {
	selPath := strings.TrimSpace(snap.sidecar.SelectedFilePath)
	p.mu.Lock()
	spec := p.previewSpec
	hasSpec := p.hasPreviewSpec
	inlineKind := p.inlinePreviewKind
	inlineTitle := p.inlinePreviewTitle
	inlineCode := p.inlinePreviewCode
	showInlineSrc := p.inlinePreviewShowSrc
	showHTMLSrc := p.previewShowHTMLSrc
	p.mu.Unlock()

	// 1. Inline code/diagram preview (HTML/SVG/Mermaid/DrawIO) -> compact 源码 toggle + 复制 + 另存为 on single header.
	if inlineKind != "" && strings.TrimSpace(inlineCode) != "" {
		srcBtn := compactKeycap(pal, "code", "源码", "切换查看内联源码", showInlineSrc)
		srcBtn.OnClick(func() {
			p.mu.Lock()
			p.inlinePreviewShowSrc = !p.inlinePreviewShowSrc
			p.mu.Unlock()
			p.localRev().Bump()
		})
		cpBtn := iconKeycapSized(pal, "copy", "复制源码", "复制 "+inlineTitle+" 源码到剪贴板", false, 26)
		cpBtn.OnClick(func() {
			writeClipboard(c, inlineCode)
			p.store.PushToast("已复制 "+inlineTitle+" 源码", state.ToastSuccess, 2*time.Second)
		})
		moreBtn := iconKeycapSized(pal, "more-horizontal", "更多预览操作", "更多内联预览操作", false, 26)
		moreBtn.PopoverMenuButton(func(m *ui.Menu) {
			m.Item("引用到对话").OnClick(func() {
				p.quoteToComposer(fmt.Sprintf("参考 %s：\n```%s\n%s\n```\n", inlineTitle, inlineKind, inlineCode), "已引用到对话输入框")
			})
			m.Item("下载 / 另存为").OnClick(func() {
				saveFn := p.saveDownloadFileFn
				if saveFn == nil {
					saveFn = defaultSaveDownloadFile
				}
				titleCopy := inlineTitle
				dataCopy := []byte(inlineCode)
				go func() {
					saved, savedPath, err := saveFn("保存内联源码", titleCopy, dataCopy)
					if err != nil {
						p.store.PushToast("保存失败: "+err.Error(), state.ToastError, 3*time.Second)
					} else if saved {
						p.store.PushToast("已保存到: "+pathBase(savedPath), state.ToastSuccess, 2500*time.Millisecond)
					}
					p.localRev().Notify()
				}()
			})
			if strings.TrimSpace(spec.TargetURL) != "" {
				m.Separator()
				m.Item("在浏览器中独立预览").OnClick(func() {
					p.effectivePluginHost().OpenSpecExternal(spec, c)
				})
			}
		}, sidecarPopoverMenuButtonOptions(pal))
		return
	}

	// 2. Office / Spreadsheet files (.xlsx/.xls/.docx/.doc/.pptx/.ppt/.pdf/.csv/.tsv):
	//    keep a 100% stationary mode switcher + external open button on the single 40px
	//    Sidecar header across ALL modes so buttons never jump or duplicate across bars.
	if selPath != "" && (bridge.IsOfficePreviewExt(selPath) || isNativeSheetFile(selPath)) {
		curMode := p.effectiveOfficeMode(selPath)
		handlerName, hasOffice := p.officePreviewAvailableFor(selPath)
		isSheet := isNativeSheetFile(selPath)
		fullPath := resolveFullPath(snap.workspace, selPath)

		if hasOffice {
			officeLabel := "Office"
			if strings.EqualFold(pathExt(selPath), ".pdf") {
				officeLabel = "原生 PDF"
			}
			offBtn := compactKeycap(pal, "layers", officeLabel, "使用本机 "+handlerName+" 嵌套预览", curMode == officeModeEmbed)
			offBtn.OnClick(func() {
				if curMode != officeModeEmbed {
					p.setOfficeMode(selPath, officeModeEmbed)
				}
			})
		}

		if isSheet {
			shBtn := compactKeycap(pal, "layout-dashboard", "原生表", "切换到原生表格视图（筛选 / 统计 / 一键发给对话分析）", curMode == officeModeSheet)
			shBtn.OnClick(func() {
				if curMode != officeModeSheet {
					p.setOfficeMode(selPath, officeModeSheet)
				}
			})
		}

		if isSheet || hasOffice {
			webLabel := "Web 视图"
			webTip := "切换到 Web 渲染视图"
			if isSheet {
				webLabel = "图表/透视"
				webTip = "切换到高级图表与透视汇总 Web 视图"
			}
			webBtn := compactKeycap(pal, "chart-line", webLabel, webTip, curMode == officeModeWebView)
			webBtn.OnClick(func() {
				if curMode != officeModeWebView {
					if isSheet {
						p.openSheetInWebView(snap, selPath)
					} else {
						p.setOfficeMode(selPath, officeModeWebView)
					}
				}
			})
		}

		openLabel := officeAppOpenLabel(selPath)
		openBtn := compactKeycap(pal, "external-link", openLabel, "使用本机桌面应用打开编辑 "+pathBase(selPath), false)
		openBtn.OnClick(func() {
			p.openInDefaultAppForSnap(snap, fullPath)
		})

		// Stationary overflow menu across ALL Office/Sheet modes so mode buttons never jump!
		moreBtn := iconKeycapSized(pal, "more-horizontal", "更多预览操作", "定位文件 / 引用到对话 / 下载 / 独立预览", false, 26)
		moreBtn.PopoverMenuButton(func(m *ui.Menu) {
			m.Item("在文件树中定位").OnClick(func() {
				p.revealFileInTree(snap, selPath)
			})
			m.Item("引用到对话").OnClick(func() {
				p.quoteFilePathToComposer(snap, fullPath)
			})
			m.Item("作为附件添加到对话").OnClick(func() {
				p.attachFileToComposer(snap, selPath)
			})
			m.Separator()
			m.Item("下载 / 另存为").OnClick(func() {
				p.downloadWorkspaceFile(snap, selPath)
			})
			m.Item("复制路径").OnClick(func() {
				writeClipboard(c, fullPath)
				p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
			})
			if snap.connectionID == "" || snap.connectionID == "local" {
				m.Item("在文件管理器中显示").OnClick(func() {
					p.revealInExplorer(snap, fullPath)
				})
			}
			if hasSpec && isSafeStandalonePreviewURL(spec.TargetURL) {
				m.Separator()
				m.Item("在浏览器中独立预览").OnClick(func() {
					p.effectivePluginHost().OpenSpecExternal(spec, c)
				})
			}
		}, sidecarPopoverMenuButtonOptions(pal))
		return
	}

	if !hasSpec {
		return
	}

	// 3. Direct raw HTML preview -> 1-click toggle between live Chromium render & editable MyGo HTML source!
	if spec.Kind == plugins_host.KindHTML && selPath != "" {
		srcLabel := "源码"
		if showHTMLSrc {
			srcLabel = "预览"
		}
		srcBtn := compactKeycap(pal, "code", srcLabel, "在实时 HTML 预览与原生源码编辑器之间切换", showHTMLSrc)
		srcBtn.OnClick(func() {
			p.mu.Lock()
			p.previewShowHTMLSrc = !p.previewShowHTMLSrc
			nextShow := p.previewShowHTMLSrc
			p.mu.Unlock()
			if nextShow {
				p.releasePreviewIfActive()
				if p.canFetch() {
					p.fetchFileContent(snap, selPath)
				}
			}
			p.localRev().Bump()
		})
	}

	// 4. Open externally in default app (or browser if remote URL) + stationary utility menu.
	if strings.TrimSpace(spec.LocalPath) != "" {
		openBtn := iconKeycapSized(pal, "external-link", "默认应用打开", "使用系统默认应用打开 "+spec.Title, false, 26)
		openBtn.OnClick(func() {
			p.openInDefaultAppForSnap(snap, spec.LocalPath)
		})
	} else if strings.TrimSpace(spec.TargetURL) != "" {
		openBtn := iconKeycapSized(pal, "external-link", "浏览器打开", "在系统浏览器中打开 "+spec.Title, false, 26)
		openBtn.OnClick(func() {
			p.effectivePluginHost().OpenSpecExternal(spec, c)
		})
	}

	if selPath != "" || strings.TrimSpace(spec.LocalPath) != "" {
		targetPath := strings.TrimSpace(spec.LocalPath)
		if targetPath == "" {
			targetPath = resolveFullPath(snap.workspace, selPath)
		}
		moreBtn := iconKeycapSized(pal, "more-horizontal", "更多预览操作", "定位文件 / 引用到对话 / 下载 / 独立预览", false, 26)
		moreBtn.PopoverMenuButton(func(m *ui.Menu) {
			if selPath != "" {
				m.Item("在文件树中定位").OnClick(func() {
					p.revealFileInTree(snap, selPath)
				})
			}
			m.Item("引用到对话").OnClick(func() {
				p.quoteFilePathToComposer(snap, targetPath)
			})
			if selPath != "" {
				m.Item("作为附件添加到对话").OnClick(func() {
					p.attachFileToComposer(snap, selPath)
				})
				m.Item("下载 / 另存为").OnClick(func() {
					p.downloadWorkspaceFile(snap, selPath)
				})
			}
			m.Separator()
			m.Item("复制路径").OnClick(func() {
				writeClipboard(c, targetPath)
				p.store.PushToast("已复制路径: "+pathBase(targetPath), state.ToastSuccess, 2*time.Second)
			})
			if snap.connectionID == "" || snap.connectionID == "local" {
				m.Item("在文件管理器中显示").OnClick(func() {
					p.revealInExplorer(snap, targetPath)
				})
			}
			if isSafeStandalonePreviewURL(spec.TargetURL) {
				m.Separator()
				m.Item("在浏览器中独立预览").OnClick(func() {
					p.effectivePluginHost().OpenSpecExternal(spec, c)
				})
			}
		}, sidecarPopoverMenuButtonOptions(pal))
	}
}

// isSafeStandalonePreviewURL ensures browser popout only opens dedicated shell-less preview
// routes (/sidecar-preview, /api/v1/files/raw, /ext-page/) or external http(s)/file URLs,
// never accidentally opening the root Astrorder main workbench shell.
func isSafeStandalonePreviewURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if u == "" || u == "/" {
		return false
	}
	return strings.HasPrefix(u, "/sidecar-preview") ||
		strings.HasPrefix(u, "/api/v1/files/raw") ||
		strings.HasPrefix(u, "/ext-page/") ||
		strings.HasPrefix(u, "http://") ||
		strings.HasPrefix(u, "https://") ||
		strings.HasPrefix(u, "file://")
}

// OpenInlinePreview opens an inline code/diagram artifact (mermaid, html, svg, drawio, excalidraw)
// in the Sidecar Preview tab, rendering cleanly across desktop WebView2 and headless/WASM.
func (p *Panel) OpenInlinePreview(kind, title, code string) {
	if p == nil || p.store == nil {
		return
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	title = strings.TrimSpace(title)
	if title == "" {
		title = inlinePreviewDefaultTitle(kind)
	}
	p.mu.Lock()
	p.inlinePreviewKind = kind
	p.inlinePreviewTitle = title
	p.inlinePreviewCode = code
	p.inlinePreviewShowSrc = false
	p.lastAutoPreviewPath = InlinePreviewPrefix + kind + ":" + title
	p.mu.Unlock()
	if spec, ok := p.buildInlinePreviewSpecForEnv(kind, title, code); ok {
		p.setPreviewSpec(spec)
	}
	p.store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = InlinePreviewPrefix + kind + ":" + title
		st.Sidecar.SelectedFileContent = code
	})
	p.OpenTab(state.SidecarPreview)
}

func inlinePreviewDefaultTitle(kind string) string {
	switch kind {
	case "mermaid":
		return "Mermaid 架构图.mmd"
	case "svg":
		return "SVG 矢量图.svg"
	case "drawio":
		return "流程图.drawio"
	case "excalidraw":
		return "手绘白板.excalidraw"
	case "three":
		return "3D 场景预览"
	default:
		return "HTML 交互预览.html"
	}
}

func parseInlinePreviewPath(raw string) (kind, title string, ok bool) {
	if !strings.HasPrefix(raw, InlinePreviewPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(raw, InlinePreviewPrefix)
	if idx := strings.IndexByte(rest, ':'); idx > 0 {
		return strings.ToLower(strings.TrimSpace(rest[:idx])), strings.TrimSpace(rest[idx+1:]), true
	}
	return strings.ToLower(strings.TrimSpace(rest)), "", true
}

// localFileURI builds a RFC 8089 file:// URI (using three slashes for Windows drive paths:
// file:///C:/path/to/file.html instead of broken file://C:/...).
func localFileURI(localPath string) string {
	slash := strings.ReplaceAll(strings.TrimSpace(localPath), "\\", "/")
	if slash == "" {
		return ""
	}
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

// pruneInlinePreviewDir keeps the temporary inline preview directory bounded (<= 32 files, <= 24h old).
func pruneInlinePreviewDir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= 24 {
		return
	}
	type aged struct {
		path string
		mod  time.Time
	}
	var list []aged
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, iErr := e.Info()
		if iErr != nil {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(full)
			continue
		}
		list = append(list, aged{path: full, mod: info.ModTime()})
	}
	if len(list) <= 32 {
		return
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].mod.Before(list[j].mod)
	})
	for i := 0; i < len(list)-32; i++ {
		_ = os.Remove(list[i].path)
	}
}

func materializeInlinePreviewHTML(kind, title, code string) string {
	if runtime.GOOS == "js" {
		return ""
	}
	sum := sha256.Sum256([]byte(kind + "\x00" + title + "\x00" + code))
	hash := hex.EncodeToString(sum[:8])
	dir := filepath.Join(os.TempDir(), "astrorder-mygo-preview")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	pruneInlinePreviewDir(dir)
	var filename, body string
	switch kind {
	case "html":
		filename = "preview-" + hash + ".html"
		body = code
	case "svg":
		filename = "preview-" + hash + ".html"
		body = fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>html,body{margin:0;height:100%%;display:flex;align-items:center;justify-content:center;background:#F7F6F2;font-family:system-ui,sans-serif}svg{max-width:96vw;max-height:94vh;height:auto}</style></head><body>%s</body></html>`, html.EscapeString(title), code)
	case "mermaid":
		filename = "diagram-" + hash + ".mmd"
		body = code
	case "drawio":
		filename = "diagram-" + hash + ".drawio"
		body = code
	case "excalidraw":
		filename = "board-" + hash + ".excalidraw"
		body = code
	case "three":
		ext := ".obj"
		if strings.HasPrefix(strings.TrimSpace(code), "{") {
			ext = ".gltf"
		}
		filename = "model-" + hash + ext
		body = code
	default:
		filename = "preview-" + hash + ".html"
		body = code
	}
	outPath := filepath.Join(dir, filename)
	if err := os.WriteFile(outPath, []byte(body), 0o600); err != nil {
		return ""
	}
	return outPath
}

func sidecarPreviewRouteURL(kind, localPath, title string) string {
	q := url.Values{}
	q.Set("path", localPath)
	q.Set("kind", kind)
	if strings.TrimSpace(title) != "" {
		q.Set("name", title)
	}
	q.Set("embed", "1")
	return "/sidecar-preview?" + q.Encode()
}

func (p *Panel) buildInlinePreviewSpecForEnv(kind, title, code string) (plugins_host.ViewerSpec, bool) {
	return buildInlinePreviewSpecWithBackend(kind, title, code, p != nil && p.canFetch())
}

func buildInlinePreviewSpec(kind, title, code string) (plugins_host.ViewerSpec, bool) {
	return buildInlinePreviewSpecWithBackend(kind, title, code, true)
}

func buildInlinePreviewSpecWithBackend(kind, title, code string, hasBackend bool) (plugins_host.ViewerSpec, bool) {
	if title == "" {
		title = inlinePreviewDefaultTitle(kind)
	}
	if runtime.GOOS == "js" {
		switch kind {
		case "html", "svg", "mermaid", "drawio", "excalidraw", "three":
			srcDocURL := bridge.RegisterSrcDocHTML(bridge.BuildInlinePreviewHTMLDocument(kind, title, code))
			specKind := plugins_host.KindHTML
			switch kind {
			case "drawio":
				specKind = plugins_host.KindDrawIO
			case "excalidraw":
				specKind = plugins_host.KindExcalidraw
			case "three":
				specKind = plugins_host.KindThree
			}
			return plugins_host.ViewerSpec{
				Kind:      specKind,
				Title:     title,
				Subtitle:  "内联 " + strings.ToUpper(kind) + " 预览",
				TargetURL: srcDocURL,
			}, true
		default:
			return plugins_host.ViewerSpec{}, false
		}
	}

	localPath := materializeInlinePreviewHTML(kind, title, code)
	switch kind {
	case "drawio":
		targetURL := "/ext-page/drawio-viewer/drawio-viewer"
		if localPath != "" {
			if hasBackend {
				targetURL = sidecarPreviewRouteURL("drawio", localPath, title)
			} else {
				targetURL = localFileURI(localPath)
			}
		}
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindDrawIO,
			PluginID:  "drawio-viewer",
			PageID:    "drawio-viewer",
			Title:     title,
			Subtitle:  "内联 Draw.io 流程图",
			TargetURL: targetURL,
			LocalPath: localPath,
		}, true
	case "excalidraw":
		targetURL := "/ext-page/excalidraw-viewer/excalidraw-viewer"
		if localPath != "" {
			if hasBackend {
				targetURL = sidecarPreviewRouteURL("excalidraw", localPath, title)
			} else {
				targetURL = localFileURI(localPath)
			}
		}
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindExcalidraw,
			PluginID:  "excalidraw-viewer",
			PageID:    "excalidraw-viewer",
			Title:     title,
			Subtitle:  "内联 Excalidraw 手绘白板",
			TargetURL: targetURL,
			LocalPath: localPath,
		}, true
	case "three":
		targetURL := "/ext-page/three-viewer/three-viewer"
		if localPath != "" {
			if hasBackend {
				targetURL = sidecarPreviewRouteURL("three", localPath, title)
			} else {
				targetURL = localFileURI(localPath)
			}
		}
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindThree,
			PluginID:  "three-viewer",
			PageID:    "three-viewer",
			Title:     title,
			Subtitle:  "3D / CAD 预览",
			TargetURL: targetURL,
			LocalPath: localPath,
		}, true
	case "mermaid":
		targetURL := ""
		if localPath != "" {
			if hasBackend {
				targetURL = sidecarPreviewRouteURL("mermaid", localPath, title)
			} else {
				targetURL = localFileURI(localPath)
			}
		}
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindHTML,
			Title:     title,
			Subtitle:  "内联 MERMAID 图表预览",
			TargetURL: targetURL,
			LocalPath: localPath,
			IconName:  "layers",
		}, true
	case "svg", "html":
		targetURL := localFileURI(localPath)
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindHTML,
			Title:     title,
			Subtitle:  "内联 " + strings.ToUpper(kind) + " 预览",
			TargetURL: targetURL,
			LocalPath: localPath,
		}, true
	default:
		return plugins_host.ViewerSpec{}, false
	}
}

// PreviewSpec returns the currently configured heavy preview specification, if any.
func (p *Panel) PreviewSpec() (plugins_host.ViewerSpec, bool) {
	if p == nil {
		return plugins_host.ViewerSpec{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.previewSpec, p.hasPreviewSpec
}

// Release frees any active embedded WebView2 / native Office preview and closes local terminals.
func (p *Panel) Release() {
	if p == nil {
		return
	}
	p.releasePreviewIfActive()
	p.releaseOfficePreviewIfActive()
	p.closePlatformTerminal()
}

// ReleasePreview immediately releases any active embedded WebView or native Office preview
// held by Sidecar without closing local terminal sessions.
func (p *Panel) ReleasePreview() {
	if p == nil {
		return
	}
	p.releasePreviewIfActive()
	p.releaseOfficePreviewIfActive()
}

func (p *Panel) releaseOfficePreviewIfActive() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.officeActive {
		p.mu.Unlock()
		return
	}
	p.officeActive = false
	oh := p.officeHost
	p.mu.Unlock()
	if oh != nil {
		oh.Release()
	}
}

// ClearPreviewActive resets Sidecar's embedded-WebView ownership flag without tearing
// down the shared pluginHost (used when another route takes over the shared host),
// while still unloading any active native Office preview owned solely by Sidecar.
func (p *Panel) ClearPreviewActive() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.previewActive = false
	p.mu.Unlock()
	p.releaseOfficePreviewIfActive()
}

func (p *Panel) setPreviewSpec(spec plugins_host.ViewerSpec) {
	p.mu.Lock()
	p.previewSpec = spec
	p.hasPreviewSpec = true
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) clearPreviewSpec() {
	p.mu.Lock()
	p.previewSpec = plugins_host.ViewerSpec{}
	p.hasPreviewSpec = false
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) getPluginHost() *plugins_host.Host {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pluginHost != nil {
		return p.pluginHost
	}
	return p.fallbackHost
}

func (p *Panel) effectivePluginHost() *plugins_host.Host {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pluginHost != nil {
		return p.pluginHost
	}
	if p.fallbackHost == nil {
		p.fallbackHost = plugins_host.New(nil, p.client, p.store)
	}
	return p.fallbackHost
}

func (p *Panel) releasePreviewIfActive() {
	p.mu.Lock()
	if !p.previewActive {
		p.mu.Unlock()
		return
	}
	p.previewActive = false
	p.dbxInjectGen++
	host := p.pluginHost
	fb := p.fallbackHost
	p.mu.Unlock()

	if host != nil {
		host.Release()
	} else if fb != nil {
		fb.Release()
	}
}

func isTextInspectableHeavyKind(kind string) bool {
	switch kind {
	case plugins_host.KindHTML, plugins_host.KindDrawIO, plugins_host.KindExcalidraw:
		return true
	default:
		return false
	}
}

type previewSyncKey struct {
	selPath      string
	selContent   string
	workspace    string
	sessionID    string
	connectionID string
}

type previewRouteKey struct {
	mode      string // "office" | "sheet" | "empty" | "html-src" | "inline-src" | "webview"
	selPath   string
	specKind  string
	specURL   string
	specLocal string
	specTitle string
	compact   bool
}

func (p *Panel) syncPreviewSelection(selPath, selContent, workspace, sessionID, connectionID string) {
	selPath = strings.TrimSpace(selPath)
	if kind, title, isInline := parseInlinePreviewPath(selPath); isInline {
		p.mu.Lock()
		changed := p.lastAutoPreviewPath != selPath || p.inlinePreviewCode != selContent
		if changed {
			p.lastAutoPreviewPath = selPath
			p.inlinePreviewKind = kind
			p.inlinePreviewTitle = title
			if p.inlinePreviewTitle == "" {
				p.inlinePreviewTitle = inlinePreviewDefaultTitle(kind)
			}
			p.inlinePreviewCode = selContent
		}
		curKind := p.inlinePreviewKind
		curTitle := p.inlinePreviewTitle
		curCode := p.inlinePreviewCode
		p.mu.Unlock()
		if changed {
			if derived, ok := p.buildInlinePreviewSpecForEnv(curKind, curTitle, curCode); ok {
				p.setPreviewSpec(derived)
			}
		}
		return
	}
	if selPath != "" && !strings.HasPrefix(selPath, DBXSQLHandoffPrefix) {
		p.mu.Lock()
		needAuto := !p.hasPreviewSpec || p.lastAutoPreviewPath != selPath
		p.mu.Unlock()
		if needAuto {
			fullPath := resolveFullPath(workspace, selPath)
			if derived, heavy := plugins_host.ViewerSpecForFile(selPath, fullPath, sessionID, connectionID); heavy {
				p.mu.Lock()
				p.lastAutoPreviewPath = selPath
				p.previewShowHTMLSrc = false
				p.inlinePreviewKind = ""
				p.inlinePreviewTitle = ""
				p.inlinePreviewCode = ""
				p.mu.Unlock()
				p.setPreviewSpec(derived)
			}
		}
	}
}

func (p *Panel) renderPreviewTab(c *ui.Context) {
	winSize := c.Size()

	// Synchronize inline code/diagram preview or newly selected heavy workspace file from store.
	ui.Watch(func() previewSyncKey {
		sc := p.trackedSidecar()
		_, sessID, sessWS, sessConn := p.trackedSessionMeta()
		return previewSyncKey{
			selPath:      sc.SelectedFilePath,
			selContent:   sc.SelectedFileContent,
			workspace:    sessWS,
			sessionID:    sessID,
			connectionID: sessConn,
		}
	}, func(cur, _ previewSyncKey) {
		p.syncPreviewSelection(cur.selPath, cur.selContent, cur.workspace, cur.sessionID, cur.connectionID)
	})

	routeMemo := ui.NewMemo(func() previewRouteKey {
		sc := p.trackedSidecar()
		p.localRev().Track()
		_, maxW := p.effectiveSplitLimits(winSize.Get().Width)
		w := clampedSidecarWidth(sc.Width, maxW)

		selPath := strings.TrimSpace(sc.SelectedFilePath)
		if selPath != "" && !strings.HasPrefix(selPath, InlinePreviewPrefix) && !strings.HasPrefix(selPath, DBXSQLHandoffPrefix) {
			mode := p.effectiveOfficeMode(selPath)
			switch mode {
			case officeModeEmbed:
				return previewRouteKey{mode: "office", selPath: selPath}
			case officeModeSheet:
				return previewRouteKey{mode: "sheet", selPath: selPath}
			}
		}

		spec, ok := p.PreviewSpec()
		if !ok {
			return previewRouteKey{mode: "empty"}
		}

		p.mu.Lock()
		inlineKind := p.inlinePreviewKind
		inlineCode := p.inlinePreviewCode
		showInlineSrc := p.inlinePreviewShowSrc
		showHTMLSrc := p.previewShowHTMLSrc
		p.mu.Unlock()

		if spec.Kind == plugins_host.KindHTML && inlineKind == "" && showHTMLSrc && selPath != "" {
			return previewRouteKey{mode: "html-src", selPath: selPath}
		}
		if inlineKind != "" && strings.TrimSpace(inlineCode) != "" && showInlineSrc {
			return previewRouteKey{mode: "inline-src", selPath: selPath}
		}
		return previewRouteKey{
			mode:      "webview",
			selPath:   selPath,
			specKind:  spec.Kind,
			specURL:   spec.TargetURL,
			specLocal: spec.LocalPath,
			specTitle: spec.Title,
			compact:   w < 760,
		}
	})

	ui.Watch(routeMemo.Get, func(rk, _ previewRouteKey) {
		if rk.mode != "office" {
			p.releaseOfficePreviewIfActive()
		}
		if rk.mode != "webview" {
			p.releasePreviewIfActive()
		}
	})

	ui.DynamicOn(routeMemo.Get, func(rk previewRouteKey) {
		switch rk.mode {
		case "office":
			p.renderNativeOfficePreview(rk.selPath, c)
		case "sheet":
			p.renderNativeSheetViewer(rk.selPath, c)
		case "empty":
			p.renderPreviewEmptyState()
		case "html-src":
			p.renderFileViewerTab(rk.selPath, c)
		case "inline-src":
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				p.localRev().Track()
				p.mu.Lock()
				code := p.inlinePreviewCode
				p.mu.Unlock()
				ui.ScrollView().Key("sidecar-inline-src-scroll").Style(s.Grow(1), s.Width(s.Fill), s.Background(pal.CodeBg)).Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(12, 14)).Children(func() {
						ui.Text(code).Style(s.Font("monospace"), s.FontSize(12), s.LineHeight(1.5), s.TextColor(pal.Ink)).Selectable()
					})
				})
			})
		case "webview":
			spec, ok := p.PreviewSpec()
			if !ok {
				p.renderPreviewEmptyState()
				return
			}
			host := p.effectivePluginHost()
			p.mu.Lock()
			p.previewActive = true
			p.mu.Unlock()

			spec.Compact = rk.compact
			spec.HideCloseButtons = true
			spec.HideToolbar = true

			ui.Column().
				Key("sidecar-preview-host-wrap").
				Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
				Children(func() {
					host.View(spec, func() {
						p.clearPreviewSpec()
						p.OpenTab(state.SidecarFiles)
					})
				})
		}
	})
}

func (p *Panel) renderNativeOfficePreview(selPath string, c *ui.Context) {
	p.releasePreviewIfActive()
	p.mu.Lock()
	oh := p.officeHost
	p.officeActive = oh != nil
	p.mu.Unlock()

	if oh == nil || !oh.Supported() {
		p.releaseOfficePreviewIfActive()
		if isNativeSheetFile(selPath) {
			p.renderNativeSheetViewer(selPath, c)
			return
		}
		p.renderPreviewEmptyState()
		return
	}

	if unsub := oh.SubscribeUI(c, func() {
		p.localRev().Bump()
	}); unsub != nil {
		ui.OnCleanup(unsub)
	}

	ui.Dynamic(func() {
		_ = p.store.ActiveSessionSig().Get()
		dark := p.store.DarkSig().Get()
		p.localRev().Track()

		pal := theme.For(dark)
		snap := p.snapshot()
		fullPath := resolveFullPath(snap.workspace, selPath)

		var fetcher bridge.OfficePreviewByteFetcher
		if p.canFetch() {
			client := p.client
			fetcher = func(ctx context.Context, fp, sid, cid string) ([]byte, error) {
				raw, _, err := client.ReadFileBytes(ctx, fp, sid, cid, 64*1024*1024)
				return raw, err
			}
		}

		ui.Column().
			Key("sidecar-office-native-host-wrap").
			Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Background(pal.CanvasBg)).
			Children(func() {
				st := oh.Render(bridge.OfficePreviewRequest{
					FilePath:     fullPath,
					SessionID:    snap.sessionID,
					ConnectionID: snap.connectionID,
					Dark:         snap.dark,
					FetchBytes:   fetcher,
				})
				if st.Error != "" {
					ui.Column().
						Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(10), s.Background(pal.CardBg)).
						Children(func() {
							if svg := theme.Icon("alert-triangle"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(22), s.TextColor(pal.Amber))
							}
							ui.Text("本机 Office 嵌套预览未能加载").Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(pal.Ink))
							ui.Text(st.Error).Style(s.FontSize(12), s.TextColor(pal.Muted))
							ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
								retryBtn := compactKeycap(pal, "refresh", "重试", "重新加载本机 Office 预览", false)
								retryBtn.OnClick(func() {
									oh.Reload()
									p.localRev().Bump()
								})
								if isNativeSheetFile(selPath) {
									shBtn := compactKeycap(pal, "layout-dashboard", "切至原生表", "使用轻量原生表格预览", true)
									shBtn.OnClick(func() {
										p.setOfficeMode(selPath, officeModeSheet)
									})
								} else {
									webBtn := compactKeycap(pal, "eye", "切至 Web 视图", "使用内置 Web 视图预览", true)
									webBtn.OnClick(func() {
										p.setOfficeMode(selPath, officeModeWebView)
									})
								}
								openBtn := compactKeycap(pal, "external-link", officeAppOpenLabel(selPath), "用本机桌面应用打开编辑", false)
								openBtn.OnClick(func() {
									p.openInDefaultAppForSnap(snap, fullPath)
								})
							})
						})
				} else if st.Loading && !st.Ready {
					label := "正在启动本机 Office 预览…"
					if strings.TrimSpace(st.HandlerName) != "" {
						label = "正在启动本机 " + st.HandlerName + "…"
					}
					ui.Column().
						Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Background(pal.CanvasBg)).
						Children(func() {
							theme.LiveSpinner(pal, 20)
							ui.Text(label).Style(s.FontSize(12.5), s.TextColor(pal.Muted), s.SingleLine(true))
						})
				}
			})
	})
}

type dbxHandoffKey struct {
	selPath    string
	selContent string
	needInject bool
	pendingSQL string
}

func (p *Panel) renderDBXTab(c *ui.Context) {
	winSize := c.Size()
	compactMemo := ui.NewMemo(func() bool {
		sc := p.trackedSidecar()
		_, maxW := p.effectiveSplitLimits(winSize.Get().Width)
		return clampedSidecarWidth(sc.Width, maxW) < 760
	})

	host := p.effectivePluginHost()
	p.mu.Lock()
	p.previewActive = true
	p.mu.Unlock()

	ui.Column().
		Key("sidecar-dbx-host-wrap").
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
		Children(func() {
			// Reactive SQL handoff status banner above the persistent WebView host.
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				p.localRev().Track()

				p.mu.Lock()
				sqlTitle := p.dbxPendingSQLTitle
				sqlText := p.dbxPendingSQLText
				injectStatus := p.dbxInjectStatus
				injectErr := p.dbxInjectErr
				p.mu.Unlock()

				if sqlText == "" {
					return
				}

				preview := strings.Join(strings.Fields(sqlText), " ")
				if len([]rune(preview)) > 72 {
					preview = string([]rune(preview)[:72]) + "…"
				}
				ui.Row().
					Key("sidecar-dbx-sql-handoff").
					Style(s.Height(34), s.Width(s.Fill), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.Background(pal.CardActive), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						if svg := theme.Icon("database"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(12.5), s.TextColor(pal.Orange), s.NoShrink(true))
						}
						ui.Text(sqlTitle).Style(s.FontSize(11), s.FontWeight(650), s.TextColor(pal.Ink), s.NoWrap(true), s.NoShrink(true))

						switch injectStatus {
						case dbxInjectStateInjecting:
							ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(2, 6), s.Radius(99), s.Background(pal.OrangeSoft), s.NoShrink(true)).Children(func() {
								theme.LiveSpinner(pal, 10)
								ui.Text("写入中…").Style(s.FontSize(10), s.FontWeight(600), s.TextColor(pal.Orange), s.NoWrap(true))
							})
						case dbxInjectStateInjected:
							ui.Box().Style(s.Padding(2, 6), s.Radius(99), s.Background(pal.EmeraldSoft), s.NoShrink(true)).Children(func() {
								ui.Text("已写入").Style(s.FontSize(10), s.FontWeight(600), s.TextColor(pal.Emerald), s.NoWrap(true))
							})
						case dbxInjectStateFailed:
							tip := injectErr
							if tip == "" {
								tip = "未能自动写入，可点击「写入 DBX」重试"
							}
							ui.Box().Style(s.Padding(2, 6), s.Radius(99), s.Background(pal.AmberSoft), s.NoShrink(true)).Tooltip(tip).Children(func() {
								ui.Text("待写入").Style(s.FontSize(10), s.FontWeight(600), s.TextColor(pal.Amber), s.NoWrap(true))
							})
						}

						ui.Text(preview).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))

						writeBtn := compactKeycap(pal, "play", "写入 DBX", "将该 SQL 写入右侧 DBX 新建/复用查询标签页（不自动执行）", injectStatus == dbxInjectStateFailed)
						writeBtn.OnClick(func() {
							p.dispatchDBXSQLInject(sqlTitle, sqlText, false)
						})
						cpBtn := compactKeycap(pal, "copy", "复制 SQL", "复制待执行 SQL 到剪贴板", false)
						cpBtn.OnClick(func() {
							writeClipboard(c, sqlText)
							p.store.PushToast("已复制 SQL 到剪贴板", state.ToastSuccess, 2*time.Second)
						})
						dismissBtn := iconKeycapSized(pal, "x", "关闭提示", "关闭 SQL 片段提示", false, 22)
						dismissBtn.OnClick(func() {
							p.mu.Lock()
							p.dbxPendingSQLTitle = ""
							p.dbxPendingSQLText = ""
							p.dbxNeedInject = false
							p.dbxInjectGen++
							p.dbxInjectStatus = ""
							p.dbxInjectErr = ""
							p.mu.Unlock()
							p.store.Update(func(st *state.State) {
								if strings.HasPrefix(st.Sidecar.SelectedFilePath, DBXSQLHandoffPrefix) {
									st.Sidecar.SelectedFilePath = ""
									st.Sidecar.SelectedFileContent = ""
								}
							})
							p.localRev().Bump()
						})
					})
			})

			// Persistent DBX WebView mount (only re-mounts if compact layout mode changes).
			ui.DynamicOn(compactMemo.Get, func(compact bool) {
				spec := dbxViewerSpec
				spec.Compact = compact
				spec.HideCloseButtons = true
				spec.HideToolbar = true
				host.View(spec, func() {
					p.CloseTab(SidecarDBX)
				})
			})
		})

	// Consume store SQL handoff & launch async Pinia SQL injection right after host.View
	// has initiated lazy WebView mount.
	ui.Watch(func() dbxHandoffKey {
		sc := p.trackedSidecar()
		p.localRev().Track()
		p.mu.Lock()
		needInject := p.dbxNeedInject
		pendingSQL := p.dbxPendingSQLText
		p.mu.Unlock()
		return dbxHandoffKey{
			selPath:    strings.TrimSpace(sc.SelectedFilePath),
			selContent: sc.SelectedFileContent,
			needInject: needInject,
			pendingSQL: pendingSQL,
		}
	}, func(cur, _ dbxHandoffKey) {
		consumedFromStore := false
		if strings.HasPrefix(cur.selPath, DBXSQLHandoffPrefix) && strings.TrimSpace(cur.selContent) != "" {
			title := strings.TrimSpace(strings.TrimPrefix(cur.selPath, DBXSQLHandoffPrefix))
			if title == "" {
				title = "对话 SQL 片段"
			}
			sqlBody := strings.TrimSpace(cur.selContent)
			p.mu.Lock()
			p.dbxPendingSQLTitle = title
			p.dbxPendingSQLText = sqlBody
			p.dbxNeedInject = true
			p.dbxInjectStatus = dbxInjectStateInjecting
			p.dbxInjectErr = ""
			p.mu.Unlock()
			consumedFromStore = true
			if p.store != nil {
				selPath := cur.selPath
				p.store.Update(func(st *state.State) {
					if st.Sidecar.SelectedFilePath == selPath {
						st.Sidecar.SelectedFilePath = ""
						st.Sidecar.SelectedFileContent = ""
					}
				})
			}
		}

		p.mu.Lock()
		sqlTitle := p.dbxPendingSQLTitle
		sqlText := p.dbxPendingSQLText
		needInject := p.dbxNeedInject
		if needInject {
			p.dbxNeedInject = false
		}
		p.previewActive = true
		p.mu.Unlock()

		if consumedFromStore {
			p.localRev().Bump()
		}
		if (needInject || consumedFromStore) && sqlText != "" {
			p.dispatchDBXSQLInject(sqlTitle, sqlText, false)
		}
	})
}

func (p *Panel) renderPreviewEmptyState() {
	viewers := plugins_host.OfficialHeavyViewers()

	ui.Dynamic(func() {
		pal := theme.For(p.store.DarkSig().Get())
		ui.ScrollView().
			Key("sidecar-preview-empty-scroll").
			Style(s.Grow(1), s.Width(s.Fill)).
			Children(func() {
				ui.Column().
					Style(s.Width(s.Fill), s.Padding(16, 14), s.Gap(12)).
					Children(func() {
						// Braun ET66 overview card
						ui.Column().
							Style(s.Width(s.Fill), s.Padding(14, 14), s.Gap(8), s.Radius(10), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
							Children(func() {
								ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
									ui.Box().
										Style(s.Width(28), s.Height(28), s.Radius(7), s.Background(pal.OrangeSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
										Children(func() {
											if svg := theme.Icon("eye"); svg != nil {
												ui.Icon(svg).Style(s.FontSize(14), s.TextColor(pal.Orange))
											}
										})
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										ui.Text("重型文件与交互预览").
											Style(s.FontSize(13), s.FontWeight(650), s.TextColor(pal.Ink), s.SingleLine(true))
										ui.Text("按需加载 · 切出即释放 WebView 内存").
											Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true))
									})
								})

								ui.Text("在「文件」标签页点击 .pptx / .docx / .xlsx / .pdf / .drawio / .excalidraw / .glb / .mp4 / .html 文件将自动在此按需预览。").
									Style(s.FontSize(12), s.LineHeight(1.5), s.TextColor(pal.Muted))

								ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
									goFiles := compactKeycap(pal, "folder", "浏览工作区文件", "返回文件树选择需要预览的文件", false)
									goFiles.OnClick(func() {
										p.OpenTab(state.SidecarFiles)
									})
									if p.store.IsPluginEnabled("browser-mirror-viewer") {
										goMirror := compactKeycap(pal, "eye", "打开浏览器镜像", "启动内嵌浏览器与实时网页预览", true)
										goMirror.OnClick(func() {
											p.OpenPreview(plugins_host.ViewerSpec{
												Kind:      plugins_host.KindBrowserMirror,
												PluginID:  "browser-mirror-viewer",
												Title:     "浏览器镜像",
												Subtitle:  "内嵌浏览器与实时网页预览",
												TargetURL: "/sidecar-preview?kind=browser-mirror&embed=1",
											})
										})
									}
								})
							})

						// Quick launchers for official heavy web viewer plugins
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Text("快速启动官方重型视图").
								Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Subtle), s.Padding(0, 2))

							for _, v := range viewers {
								spec := v
								card := ui.Row().
									Key("sidecar-preview-official-"+spec.PluginID).
									Style(
										s.Width(s.Fill), s.Padding(10, 10), s.Gap(10),
										s.Align(s.Center), s.Radius(9),
										s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border),
										s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.BorderStrong)),
										s.Cursor(s.CursorPointer),
									).
									Label(spec.Title)
								card.Children(func() {
									ui.Box().
										Style(s.Width(30), s.Height(30), s.Radius(8), s.Background(pal.WellBg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
										Children(func() {
											if svg := theme.Icon(plugins_host.KindIconName(spec.Kind)); svg != nil {
												ui.Icon(svg).Style(s.FontSize(15), s.TextColor(pal.Orange))
											}
										})
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										ui.Text(spec.Title).
											Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
										ui.Text(spec.Subtitle).
											Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"))
									})
									if svg := theme.Icon("chevron-right"); svg != nil {
										ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Subtle))
									}
								})
								card.OnClick(func() {
									p.setPreviewSpec(spec)
									p.store.Update(func(st *state.State) {
										if st.Sidecar.Width < sidecarPreviewMinWidth {
											st.Sidecar.Width = sidecarPreviewMinWidth
										}
									})
								})
							}
						})
					})
			})
	})
}
