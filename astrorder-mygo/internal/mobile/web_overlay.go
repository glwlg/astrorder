package mobile

import (
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
)

// syncWebHostAuth keeps the on-demand WKWebView / WebHost synchronized with the
// active LAN/WAN server base URL and Bearer token.
func (m *MobileApp) syncWebHostAuth(baseURL, token string) {
	if m.webHost == nil {
		return
	}
	m.webHost.SetAuthCookie(strings.TrimSpace(baseURL), strings.TrimSpace(token))
}

// resolveMobileWebURL appends embed=1, view=mobile, and theme=light|dark to a
// relative or same-origin Astrorder route (e.g. "/noosphere/voice?fullscreen=1",
// "/digest", "/im-bridge") against the active LAN/WAN server endpoint.
// Security (P1-14): Never appends ?token= to any URL (same-origin WKWebView uses
// SetAuthCookie; third-party or non-http(s) scheme URLs are never rewritten).
func (m *MobileApp) resolveMobileWebURL(relPath string, dark bool, extraParams map[string]string) string {
	raw := strings.TrimSpace(relPath)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}

	var base string
	if cl := m.Client(); cl != nil {
		base, _ = cl.Endpoint()
	}
	if strings.TrimSpace(base) == "" {
		m.mu.RLock()
		base = firstNonEmpty(m.cfg.ActiveURL, m.cfg.LANURL, m.cfg.WANURL)
		m.mu.RUnlock()
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")

	if parsed.Scheme != "" {
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" && scheme != "https" {
			// Non-HTTP(S) scheme (e.g. mailto:, tel:, astrorder:, file:): return unmodified.
			return raw
		}
		if !mobileURLMatchesOrigin(parsed, base) {
			// Third-party origin: never inject embed/view/theme/token parameters.
			return raw
		}
	}

	q := parsed.Query()
	// Strip any accidentally passed plaintext token from query parameters.
	q.Del("token")

	lowerPath := strings.ToLower(parsed.Path)
	isRawFile := strings.HasPrefix(lowerPath, "/api/v1/files/raw") ||
		strings.HasPrefix(lowerPath, "/api/v1/attachments/")
	if !isRawFile {
		if q.Get("embed") == "" {
			q.Set("embed", "1")
		}
		if q.Get("view") == "" {
			q.Set("view", "mobile")
		}
		if dark {
			q.Set("theme", "dark")
		} else {
			q.Set("theme", "light")
		}
	}
	for k, v := range extraParams {
		if strings.EqualFold(strings.TrimSpace(k), "token") {
			continue
		}
		if strings.TrimSpace(v) != "" {
			q.Set(k, strings.TrimSpace(v))
		}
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

func mobileURLMatchesOrigin(u *url.URL, base string) bool {
	if u == nil || strings.TrimSpace(base) == "" {
		return false
	}
	bu, err := url.Parse(strings.TrimSpace(base))
	if err != nil || bu.Scheme == "" || bu.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, bu.Scheme) && strings.EqualFold(u.Host, bu.Host)
}

func stripURLTokenParam(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	q := u.Query()
	if !q.Has("token") {
		return raw
	}
	q.Del("token")
	u.RawQuery = q.Encode()
	return u.String()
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
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})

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
	m.notifyUI()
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
	m.notifyUI()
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

func (m *MobileApp) renderWebOverlayView() {
	ui.Dynamic(func() {
		m.uiRev.Track()
		p := m.currentPalette()

		m.mu.RLock()
		fullscreen := m.webOverlayFullscreen
		overlayID := m.webOverlayID
		title := m.webOverlayTitle
		relPath := m.webOverlayRelPath
		extra := m.webOverlayExtra
		m.mu.RUnlock()

		// Re-resolve URL dynamically if dark/light theme changed while open.
		targetURL := m.resolveMobileWebURL(relPath, p.Dark, extra)
		if m.webHost != nil {
			sub := "按需加载原版星序页面，返回对话后立即释放内存。"
			if fullscreen {
				sub = "全息识海语音化身（支持语音唤醒、领域切换与收起返回）。"
			}
			m.webHost.SetFallbackMeta(mobNonEmpty(title, "星序视图"), sub, "")
		}

		if fullscreen {
			// Fullscreen Noosphere Avatar: MyGo's window root already applies SafeArea()
			// insets, so do NOT add duplicate SafeTop spacers here (P1-15).
			cosmicBg := s.Hex("#070911")
			bgCSS := "#070911"
			ui.Column().Key("mobile-web-avatar-fullscreen").
				Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(cosmicBg)).
				Children(func() {
					ui.Box().Key("mobile-web-avatar-host").
						Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
						Children(func() {
							if m.webHost != nil {
								m.webHost.Render(targetURL, bgCSS)
							}
							// Subtle top-left close escape hatch when running headless/fallback (in live
							// WKWebView the Avatar's own "× 收起化身" calls window.__astrorderCloseAvatar).
							if m.webHost == nil || !m.webHost.Active() {
								closePill := ui.Row().Key("mob-avatar-fallback-close").
									Style(s.Position(s.Absolute), s.Top(12), s.Left(12), s.Height(40), s.Padding(0, 14), s.Gap(5), s.Radius(99), s.Background(s.RGBA(255, 255, 255, 0.12)), s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.22)), s.Align(s.Center), s.Cursor(s.CursorPointer)).
									Label("收起化身")
								closePill.Children(func() {
									mobSVGIcon("x", 14, s.Hex("#FFFFFF"))
									ui.Text("收起化身").Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
								})
								closePill.OnClick(func() {
									m.triggerHaptic()
									m.CloseWebOverlay()
								})
							}
						})
				})
			return
		}

		// Standard on-demand WebView page (复盘 / Bot 工作室 / 成长雷达 / 备份同步 / 通道 / 哨兵 / 算力 / 工位 / 媒体文件)
		// MyGo's window root already insets SafeTop/SafeBottom, so the header uses a clean 44pt bar (P1-15).
		isVideoMedia := strings.HasPrefix(overlayID, "media-video:")
		barBg := p.CanvasBg
		if p.Dark {
			barBg = p.SidebarBg
		}
		bgCSS := bridge.LightDarkBackgroundCSS()
		if isVideoMedia {
			bgCSS = "#000000"
		} else if p.Dark {
			bgCSS = "#131416"
		} else {
			bgCSS = "#F5F4F0"
		}

		ui.Column().Key("mobile-web-page-root").
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.CanvasBg)).
			Children(func() {
				bar := ui.Row().Key("mobile-web-page-bar").Style(
					s.Width(s.Fill),
					s.Height(46),
					s.Padding(0, 8),
					s.Gap(6),
					s.Align(s.Center),
					s.Background(barBg),
					s.BorderColor(p.Border),
					s.NoShrink(true),
					s.BorderWidth(0, 0, 1, 0),
				)
				bar.Children(func() {
					backBtn := ui.ButtonBase().Key("mobile-web-back").
						Style(
							s.Height(44),
							s.Padding(0, 8),
							s.Gap(3),
							s.Radius(8),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.NoShrink(true),
							s.Hover(s.Background(p.CardHover)),
							s.Pressed(s.Background(p.CardHover)),
						).
						Label("返回")
					backBtn.Children(func() {
						mobSVGIcon("chevron-left", 16, p.Orange)
						ui.Text("返回").Style(s.FontSize(13.5), s.FontWeight(620), s.TextColor(p.Orange), s.SingleLine(true))
					})
					backBtn.OnClick(func() {
						m.triggerHaptic()
						m.CloseWebOverlay()
					})

					ui.Text(mobNonEmpty(title, "工作台页面")).
						Style(s.FontSize(15), s.FontWeight(700), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))

					m.renderCompactTopIconBtn(p, "mobile-web-reload", "", "refresh", "刷新页面", false, 0, func() {
						if m.webHost != nil {
							_ = m.webHost.Reload()
						}
					})
					m.renderCompactTopIconBtn(p, "mobile-web-external", "", "external-link", "在浏览器中打开", false, 0, func() {
						if targetURL != "" {
							safeURL := m.ResolveSafeExternalURL(stripURLTokenParam(targetURL))
							if safeURL != "" {
								m.openExternalURL(safeURL)
							}
						}
					})
				})

				ui.Box().Key("mobile-web-page-host").
					Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
					Children(func() {
						if m.webHost != nil {
							m.webHost.Render(targetURL, bgCSS)
						}
					})
			})
	})
}
