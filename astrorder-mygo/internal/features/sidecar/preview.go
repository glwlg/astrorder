package sidecar

import (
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

	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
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
	p.mu.Unlock()
	p.setPreviewSpec(spec)
	p.OpenTab(state.SidecarPreview)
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

// Release frees any active embedded WebView2 preview/DBX view and closes any spawned local terminal.
func (p *Panel) Release() {
	if p == nil {
		return
	}
	p.releasePreviewIfActive()
	p.closePlatformTerminal()
}

// ReleasePreview immediately releases any active embedded WebView held by Sidecar
// (both Heavy Preview and DBX Workbench) without closing local terminal sessions.
func (p *Panel) ReleasePreview() {
	if p == nil {
		return
	}
	p.releasePreviewIfActive()
}

// ClearPreviewActive resets Sidecar's embedded-WebView ownership flag without tearing
// down the shared pluginHost (used when another route takes over the shared host).
func (p *Panel) ClearPreviewActive() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.previewActive = false
	p.mu.Unlock()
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
				p.inlinePreviewKind = ""
				p.inlinePreviewTitle = ""
				p.inlinePreviewCode = ""
				p.mu.Unlock()
				p.setPreviewSpec(derived)
			}
		}
	}

	spec, ok := p.PreviewSpec()
	if !ok {
		p.releasePreviewIfActive()
		p.renderPreviewEmptyState(c, pal)
		return
	}

	p.mu.Lock()
	inlineKind := p.inlinePreviewKind
	inlineTitle := p.inlinePreviewTitle
	inlineCode := p.inlinePreviewCode
	showInlineSrc := p.inlinePreviewShowSrc
	p.mu.Unlock()

	host := p.effectivePluginHost()
	p.mu.Lock()
	p.previewActive = true
	p.mu.Unlock()

	spec.Compact = snap.width < 760
	spec.HideCloseButtons = true

	ui.Column(c).
		Key("sidecar-preview-host-wrap").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			if inlineKind != "" && strings.TrimSpace(inlineCode) != "" {
				ui.Row(c).
					Key("sidecar-inline-preview-bar").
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
						ui.Box(c).Padding(1, 6).Radius(5).Background(pal.OrangeSoft).Shrink(0).Children(func() {
							ui.Text(c, strings.ToUpper(inlineKind)).Font("monospace").FontSize(10).FontWeight(700).TextColor(pal.Orange).NoWrap()
						})
						ui.Text(c, inlineTitle).FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						srcBtn := compactKeycap(c, pal, "code", "源码", "切换查看内联源码", showInlineSrc)
						if srcBtn.Clicked() {
							p.mu.Lock()
							p.inlinePreviewShowSrc = !p.inlinePreviewShowSrc
							p.mu.Unlock()
						}
						cpBtn := compactKeycap(c, pal, "copy", "复制", "复制源码到剪贴板", false)
						if cpBtn.Clicked() {
							svc.WriteClipboard(inlineCode)
							p.store.PushToast("已复制 "+inlineTitle+" 源码", state.ToastSuccess, 2*time.Second)
						}
					})
				if showInlineSrc {
					ui.Scroll(c).Key("sidecar-inline-src-scroll").Grow(1).FillWidth().Background(pal.CodeBg).Children(func() {
						ui.Box(c).FillWidth().Padding(12, 14).Children(func() {
							ui.Text(c, inlineCode).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(pal.Ink).Selectable().Wrap()
						})
					})
					return
				}
			}
			host.View(c, spec, func() {
				p.clearPreviewSpec()
				p.OpenTab(state.SidecarFiles)
				svc.Invalidate()
			})
		})
}

func (p *Panel) renderDBXTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	// Capture SQL snippet handoff from Chat ("dbx-sql:<title>").
	selPath := strings.TrimSpace(snap.sidecar.SelectedFilePath)
	if strings.HasPrefix(selPath, DBXSQLHandoffPrefix) && strings.TrimSpace(snap.sidecar.SelectedFileContent) != "" {
		title := strings.TrimSpace(strings.TrimPrefix(selPath, DBXSQLHandoffPrefix))
		if title == "" {
			title = "对话 SQL 片段"
		}
		p.mu.Lock()
		p.dbxPendingSQLTitle = title
		p.dbxPendingSQLText = strings.TrimSpace(snap.sidecar.SelectedFileContent)
		p.mu.Unlock()
	}

	p.mu.Lock()
	sqlTitle := p.dbxPendingSQLTitle
	sqlText := p.dbxPendingSQLText
	p.previewActive = true
	p.mu.Unlock()

	host := p.effectivePluginHost()

	spec := dbxViewerSpec
	spec.Compact = snap.width < 760
	spec.HideCloseButtons = true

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
						ui.Text(c, preview).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						cpBtn := compactKeycap(c, pal, "copy", "复制 SQL", "复制待执行 SQL 到剪贴板以便粘贴进 DBX", false)
						if cpBtn.Clicked() {
							svc.WriteClipboard(sqlText)
							p.store.PushToast("已复制 SQL 到剪贴板", state.ToastSuccess, 2*time.Second)
						}
						dismissBtn := iconKeycapSized(c, pal, "x", "关闭提示", "关闭 SQL 片段提示", false, 22)
						if dismissBtn.Clicked() {
							p.mu.Lock()
							p.dbxPendingSQLTitle = ""
							p.dbxPendingSQLText = ""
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
