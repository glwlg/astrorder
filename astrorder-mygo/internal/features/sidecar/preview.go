package sidecar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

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
	return tab == state.SidecarPreview || tab == SidecarDBX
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
func (p *Panel) renderPreviewHeaderActions(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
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
		srcBtn := compactKeycap(c, pal, "code", "源码", "切换查看内联源码", showInlineSrc)
		if srcBtn.Clicked() {
			p.mu.Lock()
			p.inlinePreviewShowSrc = !p.inlinePreviewShowSrc
			p.mu.Unlock()
		}
		cpBtn := iconKeycapSized(c, pal, "copy", "复制源码", "复制 "+inlineTitle+" 源码到剪贴板", false, 26)
		if cpBtn.Clicked() {
			svc.WriteClipboard(inlineCode)
			p.store.PushToast("已复制 "+inlineTitle+" 源码", state.ToastSuccess, 2*time.Second)
		}
		moreBtn := iconKeycapSized(c, pal, "more-horizontal", "更多预览操作", "更多内联预览操作", false, 26)
		moreBtn.PopoverMenuButton(func(m *ui.Menu) {
			if m.Item("引用到对话").Chosen() {
				p.quoteToComposer(fmt.Sprintf("参考 %s：\n```%s\n%s\n```\n", inlineTitle, inlineKind, inlineCode), "已引用到对话输入框")
			}
			if m.Item("下载 / 另存为").Chosen() {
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
					svc.Invalidate()
				}()
			}
			if strings.TrimSpace(spec.TargetURL) != "" {
				m.Separator()
				if m.Item("在浏览器中独立预览").Chosen() {
					p.effectivePluginHost().OpenSpecExternal(spec, svc)
				}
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
			offBtn := compactKeycap(c, pal, "layers", officeLabel, "使用本机 "+handlerName+" 嵌套预览", curMode == officeModeEmbed)
			if offBtn.Clicked() && curMode != officeModeEmbed {
				p.setOfficeMode(selPath, officeModeEmbed)
				svc.Invalidate()
			}
		}

		if isSheet {
			shBtn := compactKeycap(c, pal, "layout-dashboard", "原生表", "切换到原生表格视图（筛选 / 统计 / 一键发给对话分析）", curMode == officeModeSheet)
			if shBtn.Clicked() && curMode != officeModeSheet {
				p.setOfficeMode(selPath, officeModeSheet)
				svc.Invalidate()
			}
		}

		if isSheet || hasOffice {
			webLabel := "Web 视图"
			webTip := "切换到 Web 渲染视图"
			if isSheet {
				webLabel = "图表/透视"
				webTip = "切换到高级图表与透视汇总 Web 视图"
			}
			webBtn := compactKeycap(c, pal, "chart-line", webLabel, webTip, curMode == officeModeWebView)
			if webBtn.Clicked() && curMode != officeModeWebView {
				if isSheet {
					p.openSheetInWebView(snap, selPath)
				} else {
					p.setOfficeMode(selPath, officeModeWebView)
				}
				svc.Invalidate()
			}
		}

		openLabel := officeAppOpenLabel(selPath)
		openBtn := compactKeycap(c, pal, "external-link", openLabel, "使用本机桌面应用打开编辑 "+pathBase(selPath), false)
		if openBtn.Clicked() {
			p.openInDefaultAppForSnap(snap, fullPath)
		}

		// Stationary overflow menu across ALL Office/Sheet modes so mode buttons never jump!
		moreBtn := iconKeycapSized(c, pal, "more-horizontal", "更多预览操作", "定位文件 / 引用到对话 / 下载 / 独立预览", false, 26)
		moreBtn.PopoverMenuButton(func(m *ui.Menu) {
			if m.Item("在文件树中定位").Chosen() {
				p.revealFileInTree(snap, selPath)
			}
			if m.Item("引用到对话").Chosen() {
				p.quoteFilePathToComposer(snap, fullPath)
			}
			if m.Item("作为附件添加到对话").Chosen() {
				p.attachFileToComposer(snap, selPath, svc)
			}
			m.Separator()
			if m.Item("下载 / 另存为").Chosen() {
				p.downloadWorkspaceFile(snap, selPath, svc)
			}
			if m.Item("复制路径").Chosen() {
				svc.WriteClipboard(fullPath)
				p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
			}
			if snap.connectionID == "" || snap.connectionID == "local" {
				if m.Item("在文件管理器中显示").Chosen() {
					p.revealInExplorer(snap, fullPath)
				}
			}
			if hasSpec && isSafeStandalonePreviewURL(spec.TargetURL) {
				m.Separator()
				if m.Item("在浏览器中独立预览").Chosen() {
					p.effectivePluginHost().OpenSpecExternal(spec, svc)
				}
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
		srcBtn := compactKeycap(c, pal, "code", srcLabel, "在实时 HTML 预览与原生源码编辑器之间切换", showHTMLSrc)
		if srcBtn.Clicked() {
			p.mu.Lock()
			p.previewShowHTMLSrc = !p.previewShowHTMLSrc
			nextShow := p.previewShowHTMLSrc
			p.mu.Unlock()
			if nextShow {
				p.releasePreviewIfActive()
				if p.canFetch() {
					p.fetchFileContent(snap, selPath, svc)
				}
			}
			svc.Invalidate()
		}
	}

	// 4. Open externally in default app (or browser if remote URL) + stationary utility menu.
	if strings.TrimSpace(spec.LocalPath) != "" {
		openBtn := iconKeycapSized(c, pal, "external-link", "默认应用打开", "使用系统默认应用打开 "+spec.Title, false, 26)
		if openBtn.Clicked() {
			p.openInDefaultAppForSnap(snap, spec.LocalPath)
		}
	} else if strings.TrimSpace(spec.TargetURL) != "" {
		openBtn := iconKeycapSized(c, pal, "external-link", "浏览器打开", "在系统浏览器中打开 "+spec.Title, false, 26)
		if openBtn.Clicked() {
			p.effectivePluginHost().OpenSpecExternal(spec, svc)
		}
	}

	if selPath != "" || strings.TrimSpace(spec.LocalPath) != "" {
		targetPath := strings.TrimSpace(spec.LocalPath)
		if targetPath == "" {
			targetPath = resolveFullPath(snap.workspace, selPath)
		}
		moreBtn := iconKeycapSized(c, pal, "more-horizontal", "更多预览操作", "定位文件 / 引用到对话 / 下载 / 独立预览", false, 26)
		moreBtn.PopoverMenuButton(func(m *ui.Menu) {
			if selPath != "" {
				if m.Item("在文件树中定位").Chosen() {
					p.revealFileInTree(snap, selPath)
				}
			}
			if m.Item("引用到对话").Chosen() {
				p.quoteFilePathToComposer(snap, targetPath)
			}
			if selPath != "" {
				if m.Item("作为附件添加到对话").Chosen() {
					p.attachFileToComposer(snap, selPath, svc)
				}
				if m.Item("下载 / 另存为").Chosen() {
					p.downloadWorkspaceFile(snap, selPath, svc)
				}
			}
			m.Separator()
			if m.Item("复制路径").Chosen() {
				svc.WriteClipboard(targetPath)
				p.store.PushToast("已复制路径: "+pathBase(targetPath), state.ToastSuccess, 2*time.Second)
			}
			if snap.connectionID == "" || snap.connectionID == "local" {
				if m.Item("在文件管理器中显示").Chosen() {
					p.revealInExplorer(snap, targetPath)
				}
			}
			if isSafeStandalonePreviewURL(spec.TargetURL) {
				m.Separator()
				if m.Item("在浏览器中独立预览").Chosen() {
					p.effectivePluginHost().OpenSpecExternal(spec, svc)
				}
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
	if spec, ok := buildInlinePreviewSpec(kind, title, code); ok {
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
	var filename, body string
	switch kind {
	case "html":
		filename = "preview-" + hash + ".html"
		body = code
	case "svg":
		filename = "preview-" + hash + ".html"
		body = fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>html,body{margin:0;height:100%%;display:flex;align-items:center;justify-content:center;background:#F7F6F2;font-family:system-ui,sans-serif}svg{max-width:96vw;max-height:94vh;height:auto}</style></head><body>%s</body></html>`, html.EscapeString(title), code)
	case "mermaid":
		filename = "mermaid-" + hash + ".html"
		body = fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>body{margin:0;padding:24px;background:#F7F6F2;color:#181713;font-family:ui-monospace,SFMono-Regular,Menlo,monospace}pre{white-space:pre-wrap;background:#FFFFFF;border:1px solid #E2DFD6;border-radius:10px;padding:16px;line-height:1.55}</style></head><body><h3>%s</h3><pre class="mermaid">%s</pre></body></html>`, html.EscapeString(title), html.EscapeString(title), html.EscapeString(code))
	case "drawio":
		filename = "diagram-" + hash + ".drawio"
		body = code
	case "excalidraw":
		filename = "board-" + hash + ".excalidraw"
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

func buildInlinePreviewSpec(kind, title, code string) (plugins_host.ViewerSpec, bool) {
	if title == "" {
		title = inlinePreviewDefaultTitle(kind)
	}
	localPath := materializeInlinePreviewHTML(kind, title, code)
	switch kind {
	case "drawio":
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindDrawIO,
			PluginID:  "drawio-viewer",
			PageID:    "drawio-viewer",
			Title:     title,
			Subtitle:  "内联 Draw.io 流程图",
			TargetURL: "/ext-page/drawio-viewer/drawio-viewer",
			LocalPath: localPath,
		}, true
	case "excalidraw":
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindExcalidraw,
			PluginID:  "excalidraw-viewer",
			PageID:    "excalidraw-viewer",
			Title:     title,
			Subtitle:  "内联 Excalidraw 手绘白板",
			TargetURL: "/ext-page/excalidraw-viewer/excalidraw-viewer",
			LocalPath: localPath,
		}, true
	case "three":
		return plugins_host.ViewerSpec{
			Kind:      plugins_host.KindThree,
			PluginID:  "three-viewer",
			PageID:    "three-viewer",
			Title:     title,
			Subtitle:  "3D / CAD 预览",
			TargetURL: "/ext-page/three-viewer/three-viewer",
			LocalPath: localPath,
		}, true
	case "mermaid", "svg", "html":
		targetURL := ""
		if localPath != "" {
			targetURL = "file://" + filepath.ToSlash(localPath)
		}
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
}

func (p *Panel) clearPreviewSpec() {
	p.mu.Lock()
	p.previewSpec = plugins_host.ViewerSpec{}
	p.hasPreviewSpec = false
	p.mu.Unlock()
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

func (p *Panel) renderPreviewTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	// Sync inline code/diagram preview or newly clicked heavy workspace file from store.
	selPath := strings.TrimSpace(snap.sidecar.SelectedFilePath)
	if kind, title, isInline := parseInlinePreviewPath(selPath); isInline {
		p.mu.Lock()
		changed := p.lastAutoPreviewPath != selPath || p.inlinePreviewCode != snap.sidecar.SelectedFileContent
		if changed {
			p.lastAutoPreviewPath = selPath
			p.inlinePreviewKind = kind
			p.inlinePreviewTitle = title
			if p.inlinePreviewTitle == "" {
				p.inlinePreviewTitle = inlinePreviewDefaultTitle(kind)
			}
			p.inlinePreviewCode = snap.sidecar.SelectedFileContent
		}
		curKind := p.inlinePreviewKind
		curTitle := p.inlinePreviewTitle
		curCode := p.inlinePreviewCode
		p.mu.Unlock()
		if changed {
			if derived, ok := buildInlinePreviewSpec(curKind, curTitle, curCode); ok {
				p.setPreviewSpec(derived)
			}
		}
	} else if selPath != "" && !strings.HasPrefix(selPath, DBXSQLHandoffPrefix) {
		p.mu.Lock()
		needAuto := !p.hasPreviewSpec || p.lastAutoPreviewPath != selPath
		p.mu.Unlock()
		if needAuto {
			fullPath := resolveFullPath(snap.workspace, selPath)
			if derived, heavy := plugins_host.ViewerSpecForFile(selPath, fullPath, snap.sessionID, snap.connectionID); heavy {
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

	// Route Office & Spreadsheet files according to effective mode:
	//   - "office": Native Windows Microsoft Office / WPS IPreviewHandler embedded in Sidecar HWND (zero WebView2!)
	//   - "sheet":  Native MyGo virtualized spreadsheet viewer (instant search/sort/stats + direct AI handoff)
	//   - "webview": Zero-chrome WebView viewer (HTML direct / Chart Studio / Docx/Pptx/Pdf fallback)
	if selPath != "" && !strings.HasPrefix(selPath, InlinePreviewPrefix) && !strings.HasPrefix(selPath, DBXSQLHandoffPrefix) {
		mode := p.effectiveOfficeMode(selPath)
		switch mode {
		case officeModeEmbed:
			p.renderNativeOfficePreview(c, pal, snap, selPath, svc)
			return
		case officeModeSheet:
			p.releaseOfficePreviewIfActive()
			p.renderNativeSheetViewer(c, pal, snap, selPath, svc)
			return
		}
	}
	p.releaseOfficePreviewIfActive()

	spec, ok := p.PreviewSpec()
	if !ok {
		p.releasePreviewIfActive()
		p.renderPreviewEmptyState(c, pal)
		return
	}

	p.mu.Lock()
	inlineKind := p.inlinePreviewKind
	inlineCode := p.inlinePreviewCode
	showInlineSrc := p.inlinePreviewShowSrc
	showHTMLSrc := p.previewShowHTMLSrc
	p.mu.Unlock()

	// If user toggled HTML "源码" mode in the Sidecar header, release WebView2 and open
	// the native editable MyGo code viewer directly in-place.
	if spec.Kind == plugins_host.KindHTML && inlineKind == "" && showHTMLSrc && selPath != "" {
		p.releasePreviewIfActive()
		p.renderFileViewerTab(c, pal, snap, selPath, svc)
		return
	}

	if inlineKind != "" && strings.TrimSpace(inlineCode) != "" && showInlineSrc {
		p.releasePreviewIfActive()
		ui.Scroll(c).Key("sidecar-inline-src-scroll").Grow(1).FillWidth().Background(pal.CodeBg).Children(func() {
			ui.Box(c).FillWidth().Padding(12, 14).Children(func() {
				ui.Text(c, inlineCode).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(pal.Ink).Selectable().Wrap()
			})
		})
		return
	}

	host := p.effectivePluginHost()
	p.mu.Lock()
	p.previewActive = true
	p.mu.Unlock()

	spec.Compact = snap.width < 760
	spec.HideCloseButtons = true
	spec.HideToolbar = true

	ui.Column(c).
		Key("sidecar-preview-host-wrap").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			host.View(c, spec, func() {
				p.clearPreviewSpec()
				p.OpenTab(state.SidecarFiles)
				svc.Invalidate()
			})
		})
}

func (p *Panel) renderNativeOfficePreview(c *ui.Context, pal theme.Palette, snap panelSnapshot, selPath string, svc ui.Services) {
	p.releasePreviewIfActive()
	p.mu.Lock()
	oh := p.officeHost
	p.officeActive = oh != nil
	p.mu.Unlock()

	fullPath := resolveFullPath(snap.workspace, selPath)
	if oh == nil || !oh.Supported() {
		p.releaseOfficePreviewIfActive()
		if isNativeSheetFile(selPath) {
			p.renderNativeSheetViewer(c, pal, snap, selPath, svc)
			return
		}
		p.setOfficeMode(selPath, officeModeWebView)
		svc.Invalidate()
		return
	}

	var fetcher bridge.OfficePreviewByteFetcher
	if p.canFetch() {
		client := p.client
		fetcher = func(ctx context.Context, fp, sid, cid string) ([]byte, error) {
			raw, _, err := client.ReadFileBytes(ctx, fp, sid, cid, 64*1024*1024)
			return raw, err
		}
	}

	ui.Column(c).
		Key("sidecar-office-native-host-wrap").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Background(pal.CanvasBg).
		Children(func() {
			st := oh.Render(c, bridge.OfficePreviewRequest{
				FilePath:     fullPath,
				SessionID:    snap.sessionID,
				ConnectionID: snap.connectionID,
				Dark:         snap.dark,
				FetchBytes:   fetcher,
			})
			if st.Error != "" {
				ui.Column(c).
					Absolute().
					Fill().
					Center().
					Padding(24).
					Gap(10).
					Background(pal.CardBg).
					Children(func() {
						if svg := theme.Icon("alert-triangle"); svg != nil {
							ui.Icon(c, svg).FontSize(22).TextColor(pal.Amber)
						}
						ui.Text(c, "本机 Office 嵌套预览未能加载").FontSize(13.5).FontWeight(650).TextColor(pal.Ink)
						ui.Text(c, st.Error).FontSize(12).TextColor(pal.Muted).Wrap()
						ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingTop(4).Children(func() {
							retryBtn := compactKeycap(c, pal, "refresh", "重试", "重新加载本机 Office 预览", false)
							if retryBtn.Clicked() {
								oh.Reload()
							}
							if isNativeSheetFile(selPath) {
								shBtn := compactKeycap(c, pal, "layout-dashboard", "切至原生表", "使用轻量原生表格预览", true)
								if shBtn.Clicked() {
									p.setOfficeMode(selPath, officeModeSheet)
									svc.Invalidate()
								}
							} else {
								webBtn := compactKeycap(c, pal, "eye", "切至 Web 视图", "使用内置 Web 视图预览", true)
								if webBtn.Clicked() {
									p.setOfficeMode(selPath, officeModeWebView)
									svc.Invalidate()
								}
							}
							openBtn := compactKeycap(c, pal, "external-link", officeAppOpenLabel(selPath), "用本机桌面应用打开编辑", false)
							if openBtn.Clicked() {
								p.openInDefaultAppForSnap(snap, fullPath)
							}
						})
					})
			} else if st.Loading && !st.Ready {
				label := "正在启动本机 Office 预览…"
				if strings.TrimSpace(st.HandlerName) != "" {
					label = "正在启动本机 " + st.HandlerName + "…"
				}
				ui.Column(c).
					Absolute().
					Fill().
					Center().
					Gap(10).
					Background(pal.CanvasBg).
					Children(func() {
						theme.LiveSpinner(c, pal, 20)
						ui.Text(c, label).FontSize(12.5).TextColor(pal.Muted).SingleLine()
					})
			}
		})
}

func (p *Panel) renderDBXTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	// Capture SQL snippet handoff from Chat ("dbx-sql:<title>") and immediately consume it
	// from store so clicking "在 DBX 打开" again on the same SQL always re-triggers injection,
	// while switching tabs away and back to DBX never spuriously re-injects stale SQL.
	selPath := strings.TrimSpace(snap.sidecar.SelectedFilePath)
	consumedFromStore := false
	if strings.HasPrefix(selPath, DBXSQLHandoffPrefix) && strings.TrimSpace(snap.sidecar.SelectedFileContent) != "" {
		title := strings.TrimSpace(strings.TrimPrefix(selPath, DBXSQLHandoffPrefix))
		if title == "" {
			title = "对话 SQL 片段"
		}
		sqlBody := strings.TrimSpace(snap.sidecar.SelectedFileContent)
		p.mu.Lock()
		p.dbxPendingSQLTitle = title
		p.dbxPendingSQLText = sqlBody
		p.dbxNeedInject = true
		p.dbxInjectStatus = dbxInjectStateInjecting
		p.dbxInjectErr = ""
		p.mu.Unlock()
		consumedFromStore = true
		if p.store != nil {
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
	injectStatus := p.dbxInjectStatus
	injectErr := p.dbxInjectErr
	p.previewActive = true
	p.mu.Unlock()

	host := p.effectivePluginHost()

	spec := dbxViewerSpec
	spec.Compact = snap.width < 760
	spec.HideCloseButtons = true
	spec.HideToolbar = true

	ui.Column(c).
		Key("sidecar-dbx-host-wrap").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			if sqlText != "" {
				preview := strings.Join(strings.Fields(sqlText), " ")
				if len([]rune(preview)) > 72 {
					preview = string([]rune(preview)[:72]) + "…"
				}
				ui.Row(c).
					Key("sidecar-dbx-sql-handoff").
					Height(34).
					FillWidth().
					Padding(0, 10).
					Gap(6).
					AlignItems(ui.Center).
					Background(pal.CardActive).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						if svg := theme.Icon("database"); svg != nil {
							ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Orange).Shrink(0)
						}
						ui.Text(c, sqlTitle).FontSize(11).FontWeight(650).TextColor(pal.Ink).NoWrap().Shrink(0)

						switch injectStatus {
						case dbxInjectStateInjecting:
							ui.Row(c).Gap(4).AlignItems(ui.Center).Padding(2, 6).Radius(99).Background(pal.OrangeSoft).Shrink(0).Children(func() {
								theme.LiveSpinner(c, pal, 10)
								ui.Text(c, "写入中…").FontSize(10).FontWeight(600).TextColor(pal.Orange).NoWrap()
							})
						case dbxInjectStateInjected:
							ui.Box(c).Padding(2, 6).Radius(99).Background(pal.EmeraldSoft).Shrink(0).Children(func() {
								ui.Text(c, "已写入").FontSize(10).FontWeight(600).TextColor(pal.Emerald).NoWrap()
							})
						case dbxInjectStateFailed:
							tip := injectErr
							if tip == "" {
								tip = "未能自动写入，可点击「写入 DBX」重试"
							}
							ui.Box(c).Padding(2, 6).Radius(99).Background(pal.AmberSoft).Tooltip(tip).Shrink(0).Children(func() {
								ui.Text(c, "待写入").FontSize(10).FontWeight(600).TextColor(pal.Amber).NoWrap()
							})
						}

						ui.Text(c, preview).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)

						writeBtn := compactKeycap(c, pal, "play", "写入 DBX", "将该 SQL 写入右侧 DBX 新建/复用查询标签页（不自动执行）", injectStatus == dbxInjectStateFailed)
						if writeBtn.Clicked() {
							p.dispatchDBXSQLInject(sqlTitle, sqlText, false, svc)
						}
						cpBtn := compactKeycap(c, pal, "copy", "复制 SQL", "复制待执行 SQL 到剪贴板", false)
						if cpBtn.Clicked() {
							svc.WriteClipboard(sqlText)
							p.store.PushToast("已复制 SQL 到剪贴板", state.ToastSuccess, 2*time.Second)
						}
						dismissBtn := iconKeycapSized(c, pal, "x", "关闭提示", "关闭 SQL 片段提示", false, 22)
						if dismissBtn.Clicked() {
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
						}
					})
			}
			host.View(c, spec, func() {
				p.CloseTab(SidecarDBX)
				svc.Invalidate()
			})
		})

	// Launch async Pinia SQL injection right after host.View has initiated lazy WebView mount.
	if (needInject || consumedFromStore) && sqlText != "" {
		p.dispatchDBXSQLInject(sqlTitle, sqlText, false, svc)
	}
}

func (p *Panel) renderPreviewEmptyState(c *ui.Context, pal theme.Palette) {
	viewers := plugins_host.OfficialHeavyViewers()

	ui.Scroll(c).
		Key("sidecar-preview-empty-scroll").
		Grow(1).
		FillWidth().
		Children(func() {
			ui.Column(c).
				FillWidth().
				Padding(16, 14).
				Gap(12).
				Children(func() {
					// Braun ET66 overview card
					ui.Column(c).
						FillWidth().
						Padding(14, 14).
						Gap(8).
						Radius(10).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Box(c).
									Size(28, 28).
									Radius(7).
									Background(pal.OrangeSoft).
									Center().
									Shrink(0).
									Children(func() {
										if svg := theme.Icon("eye"); svg != nil {
											ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange)
										}
									})
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, "重型文件与交互预览").
										FontSize(13).
										FontWeight(650).
										TextColor(pal.Ink).
										SingleLine()
									ui.Text(c, "按需加载 · 切出即释放 WebView 内存").
										FontSize(11).
										TextColor(pal.Muted).
										SingleLine()
								})
							})

							ui.Text(c, "在「文件」标签页点击 .pptx / .docx / .xlsx / .pdf / .drawio / .excalidraw / .glb / .mp4 / .html 文件将自动在此按需预览。").
								FontSize(12).
								LineHeight(1.5).
								TextColor(pal.Muted)

							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								goFiles := compactKeycap(c, pal, "folder", "浏览工作区文件", "返回文件树选择需要预览的文件", false)
								if goFiles.Clicked() {
									p.OpenTab(state.SidecarFiles)
								}
							})
						})

					// Quick launchers for official heavy web viewer plugins
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Text(c, "快速启动官方重型视图").
							FontSize(11.5).
							FontWeight(600).
							TextColor(pal.Subtle).
							Padding(0, 2)

						for _, v := range viewers {
							spec := v
							card := ui.Row(c).
								Key("sidecar-preview-official-"+spec.PluginID).
								FillWidth().
								Padding(10, 10).
								Gap(10).
								AlignItems(ui.Center).
								Radius(9).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Cursor(ui.CursorPointer).
								Label(spec.Title)
							if card.Hovered() {
								card.Background(pal.CardHover).Border(1, pal.BorderStrong)
							}
							card.Children(func() {
								ui.Box(c).
									Size(30, 30).
									Radius(8).
									Background(pal.WellBg).
									Center().
									Shrink(0).
									Children(func() {
										if svg := theme.Icon(plugins_host.KindIconName(spec.Kind)); svg != nil {
											ui.Icon(c, svg).FontSize(15).TextColor(pal.Orange)
										}
									})
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, spec.Title).
										FontSize(12.5).
										FontWeight(600).
										TextColor(pal.Ink).
										SingleLine().
										Ellipsis("…")
									ui.Text(c, spec.Subtitle).
										FontSize(11).
										TextColor(pal.Muted).
										SingleLine().
										Ellipsis("…")
								})
								if svg := theme.Icon("chevron-right"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(pal.Subtle)
								}
							})
							if card.Clicked() {
								p.setPreviewSpec(spec)
								p.store.Update(func(st *state.State) {
									if st.Sidecar.Width < sidecarPreviewMinWidth {
										st.Sidecar.Width = sidecarPreviewMinWidth
									}
								})
							}
						}
					})
				})
		})
}
