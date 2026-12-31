package mobile

import (
	"net/url"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// syncWebHostAuth keeps the on-demand WKWebView / WebHost synchronized with the
// active LAN/WAN server base URL and Bearer token.
func (m *MobileApp) syncWebHostAuth(baseURL, token string) {
	if m.webHost == nil {
		return
	}
	m.webHost.SetAuthCookie(strings.TrimSpace(baseURL), strings.TrimSpace(token))
}

// resolveMobileWebURL appends embed=1, theme=light|dark, optional realm, and active
// bearer token to a relative Astrorder route (e.g. "/noosphere/voice?fullscreen=1",
// "/digest", "/im-bridge") against the active LAN/WAN server endpoint.
func (m *MobileApp) resolveMobileWebURL(relPath string, dark bool, extraParams map[string]string) string {
	raw := strings.TrimSpace(relPath)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := parsed.Query()
	isRawFile := strings.HasPrefix(strings.ToLower(parsed.Path), "/api/v1/files/raw")
	if !isRawFile {
		if q.Get("embed") == "" {
			q.Set("embed", "1")
		}
		if dark {
			q.Set("theme", "dark")
		} else {
			q.Set("theme", "light")
		}
	}
	for k, v := range extraParams {
		if strings.TrimSpace(v) != "" {
			q.Set(k, strings.TrimSpace(v))
		}
	}

	var base, tok string
	if cl := m.Client(); cl != nil {
		base, tok = cl.Endpoint()
	}
	if strings.TrimSpace(base) == "" {
		m.mu.RLock()
		base = firstNonEmpty(m.cfg.ActiveURL, m.cfg.LANURL, m.cfg.WANURL)
		if tok == "" {
			tok = m.cfg.Token
		}
		m.mu.RUnlock()
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if tok = strings.TrimSpace(tok); tok != "" {
		q.Set("token", tok)
	}
	parsed.RawQuery = q.Encode()
	if parsed.Scheme != "" {
		return parsed.String()
	}
	if base == "" {
		return parsed.String()
	}
	pathPart := parsed.String()
	if !strings.HasPrefix(pathPart, "/") {
		pathPart = "/" + pathPart
	}
	return base + pathPart
}

// openNoosphereAvatar opens the full-screen 3D holographic Noosphere Voice Avatar
// (/noosphere/voice?embed=1&fullscreen=1) on-demand via WKWebView / bridge.WebHost.
// The Avatar collapses itself cleanly via window.__astrorderCloseAvatar() -> CloseWebOverlay().
func (m *MobileApp) openNoosphereAvatar(realmID string) {
	realmID = strings.TrimSpace(realmID)
	if realmID == "" && m.store != nil {
		m.store.Read(func(st *state.State) {
			realmID = firstNonEmpty(st.Noosphere.ActiveRealmID, st.Noosphere.Glance.ActiveRealmID)
			if realmID == "" && st.Noosphere.Concierge != nil {
				realmID = apiConciergeRealmID(st.Noosphere.Concierge)
			}
		})
	}
	extra := map[string]string{
		"fullscreen": "1",
	}
	if realmID != "" {
		extra["realm"] = realmID
	}
	m.openMobileWebPageWithParams("noosphere-avatar", "识海化身", "/noosphere/voice?embed=1", true, extra)
}

// openMobileWebPage opens any shell-less Astrorder Web/Plugin page (?embed=1) inside the
// on-demand native WKWebView host, with a compact native Back/Refresh header bar.
func (m *MobileApp) openMobileWebPage(id, title, relPath string, fullscreen bool) {
	m.openMobileWebPageWithParams(id, title, relPath, fullscreen, nil)
}

func (m *MobileApp) openMobileWebPageWithParams(id, title, relPath string, fullscreen bool, extraParams map[string]string) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}

	dark := false
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			dark = st.Dark
		})
	}
	if cl := m.Client(); cl != nil {
		base, tok := cl.Endpoint()
		m.syncWebHostAuth(base, tok)
	}

	targetURL := m.resolveMobileWebURL(relPath, dark, extraParams)
	m.mu.Lock()
	m.webOverlayOpen = true
	m.webOverlayFullscreen = fullscreen
	m.webOverlayID = id
	m.webOverlayTitle = title
	m.webOverlayRelPath = relPath
	m.webOverlayExtra = extraParams
	m.webOverlayURL = targetURL
	m.webOverlayRev++
	m.mu.Unlock()
	m.triggerHaptic()
	m.Invalidate()
}

// CloseWebOverlay dismisses the active on-demand WebView overlay (Avatar or plugin page)
// and immediately releases WKWebView memory (0 MB idle footprint).
func (m *MobileApp) CloseWebOverlay() {
	m.mu.Lock()
	wasOpen := m.webOverlayOpen
	m.webOverlayOpen = false
	m.webOverlayFullscreen = false
	m.webOverlayID = ""
	m.webOverlayTitle = ""
	m.webOverlayRelPath = ""
	m.webOverlayExtra = nil
	m.webOverlayURL = ""
	m.webOverlayRev++
	m.mu.Unlock()

	if !wasOpen {
		return
	}
	if m.webHost != nil {
		m.webHost.Release()
	}
	m.Invalidate()
}

// WebOverlayOpen reports whether an on-demand WebView page or fullscreen Avatar is open.
func (m *MobileApp) WebOverlayOpen() bool {
	m.mu.RLock()
	open := m.webOverlayOpen
	m.mu.RUnlock()
	return open
}

// WebOverlayID returns the identifier of the currently open WebView overlay (e.g. "noosphere-avatar").
func (m *MobileApp) WebOverlayID() string {
	m.mu.RLock()
	id := m.webOverlayID
	m.mu.RUnlock()
	return id
}

// WebOverlayURL returns the resolved URL of the active WebView overlay.
func (m *MobileApp) WebOverlayURL() string {
	m.mu.RLock()
	u := m.webOverlayURL
	m.mu.RUnlock()
	return u
}

func (m *MobileApp) renderWebOverlayView(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.mu.RLock()
	fullscreen := m.webOverlayFullscreen
	overlayID := m.webOverlayID
	title := m.webOverlayTitle
	relPath := m.webOverlayRelPath
	extra := m.webOverlayExtra
	m.mu.RUnlock()

	// Re-resolve URL dynamically if dark/light theme changed while open.
	targetURL := m.resolveMobileWebURL(relPath, snap.Dark, extra)
	if m.webHost != nil {
		sub := "按需加载原版星序页面，返回对话后立即释放内存。"
		if fullscreen {
			sub = "全息识海语音化身（支持语音唤醒、领域切换与收起返回）。"
		}
		m.webHost.SetFallbackMeta(mobNonEmpty(title, "星序视图"), sub, "")
	}

	if fullscreen {
		// Fullscreen Noosphere Avatar: cosmic dark top safe-area fill so Dynamic Island blends
		// cleanly, while mounting WKWebView below SafeTop so Avatar's built-in "收起化身" bar
		// is 100% visible and tappable on every iPhone.
		cosmicBg := ui.Hex("#070911")
		bgCSS := "#070911"
		ui.Column(c.Key("mobile-web-avatar-fullscreen")).
			Fill().
			Background(cosmicBg).
			Children(func() {
				if snap.SafeTop > 0 {
					ui.Box(c).
						FillWidth().
						Height(snap.SafeTop).
						Margin(-snap.SafeTop, 0, 0, 0).
						Background(cosmicBg).
						Shrink(0)
				}
				ui.Box(c.Key("mobile-web-avatar-host")).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Children(func() {
						if m.webHost != nil {
							m.webHost.Render(c, targetURL, bgCSS)
						}
						// Subtle top-left close escape hatch when running headless/fallback (in live
						// WKWebView the Avatar's own "× 收起化身" calls window.__astrorderCloseAvatar).
						if m.webHost == nil || !m.webHost.Active() {
							closePill := ui.Row(c.Key("mob-avatar-fallback-close")).
								Absolute().
								Top(12).
								Left(12).
								Height(34).
								Padding(0, 12).
								Gap(5).
								Radius(99).
								Background(ui.RGBA(255, 255, 255, 0.12)).
								Border(1, ui.RGBA(255, 255, 255, 0.22)).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("收起化身")
							closePill.Children(func() {
								mobSVGIcon(c, "x", 14, ui.Hex("#FFFFFF"))
								ui.Text(c, "收起化身").FontSize(12.5).FontWeight(650).TextColor(ui.Hex("#FFFFFF")).SingleLine()
							})
							if closePill.Clicked() {
								m.triggerHaptic()
								m.CloseWebOverlay()
							}
						}
					})
			})
		return
	}

	// Standard on-demand WebView page (复盘 / Bot 工作室 / 成长雷达 / 备份同步 / 通道 / 哨兵 / 算力 / 工位 / 媒体文件)
	isVideoMedia := strings.HasPrefix(overlayID, "media-video:")
	barBg := p.CanvasBg
	if p.Dark {
		barBg = p.SidebarBg
	}
	bgCSS := bridge.LightDarkBackgroundCSS()
	if isVideoMedia {
		bgCSS = "#000000"
	} else if snap.Dark {
		bgCSS = "#131416"
	} else {
		bgCSS = "#F5F4F0"
	}

	ui.Column(c.Key("mobile-web-page-root")).
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			bar := ui.Row(c.Key("mobile-web-page-bar")).
				FillWidth().
				Height(44+snap.SafeTop).
				Padding(snap.SafeTop, 8, 0, 8).
				Gap(6).
				AlignItems(ui.Center).
				Background(barBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0)
			if snap.SafeTop > 0 {
				bar.Margin(-snap.SafeTop, 0, 0, 0)
			}
			bar.Children(func() {
				backBtn := ui.ButtonBase(c.Key("mobile-web-back")).
					Height(34).
					Padding(0, 8).
					Gap(3).
					Radius(8).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("返回").
					Shrink(0)
				if backBtn.Pressed() || backBtn.Hovered() {
					backBtn.Background(p.CardHover)
				}
				backBtn.Children(func() {
					mobSVGIcon(c, "chevron-left", 16, p.Orange)
					ui.Text(c, "返回").FontSize(13.5).FontWeight(620).TextColor(p.Orange).SingleLine()
				})
				if backBtn.Clicked() {
					m.triggerHaptic()
					m.CloseWebOverlay()
				}

				ui.Text(c, mobNonEmpty(title, "工作台页面")).
					FontSize(15).
					FontWeight(700).
					TextColor(p.Ink).
					Grow(1).
					MinWidth(0).
					SingleLine().
					Ellipsis("…")

				m.renderCompactTopIconBtn(c, p, "mobile-web-reload", "", "refresh", "刷新页面", false, 0, func() {
					if m.webHost != nil {
						_ = m.webHost.Reload()
					}
				})
				m.renderCompactTopIconBtn(c, p, "mobile-web-external", "", "external-link", "在浏览器中打开", false, 0, func() {
					if targetURL != "" {
						go func(u string) {
							_ = mygo.Shell.OpenExternal(u)
						}(targetURL)
					}
				})
			})

			ui.Box(c.Key("mobile-web-page-host")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					if m.webHost != nil {
						m.webHost.Render(c, targetURL, bgCSS)
					}
				})
		})
}
