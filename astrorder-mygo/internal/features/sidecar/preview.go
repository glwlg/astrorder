package sidecar

import (
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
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
	p.setPreviewSpec(spec)
	p.OpenTab(state.SidecarPreview)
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
	spec, ok := p.PreviewSpec()
	if !ok && snap.sidecar.SelectedFilePath != "" {
		fullPath := resolveFullPath(snap.workspace, snap.sidecar.SelectedFilePath)
		if derived, heavy := plugins_host.ViewerSpecForFile(snap.sidecar.SelectedFilePath, fullPath, snap.sessionID, snap.connectionID); heavy {
			p.setPreviewSpec(derived)
			spec = derived
			ok = true
		}
	}

	if !ok {
		p.releasePreviewIfActive()
		p.renderPreviewEmptyState(c, pal)
		return
	}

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
			host.View(c, spec, func() {
				p.clearPreviewSpec()
				p.OpenTab(state.SidecarFiles)
				svc.Invalidate()
			})
		})
}

func (p *Panel) renderDBXTab(c *ui.Context, _ theme.Palette, snap panelSnapshot, svc ui.Services) {
	host := p.effectivePluginHost()
	p.mu.Lock()
	p.previewActive = true
	p.mu.Unlock()

	spec := dbxViewerSpec
	spec.Compact = snap.width < 760
	spec.HideCloseButtons = true

	ui.Column(c).
		Key("sidecar-dbx-host-wrap").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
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
