package plugins_host

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	toolbarHeight        float32 = 48
	compactToolbarHeight float32 = 34
)

// Host renders the Braun ET66 Dynamic Plugin & Heavy Web Viewer Host toolbar
// and viewport, delegating native embedded rendering to bridge.WebHost when
// supported and falling back to a rich external-open card otherwise.
type Host struct {
	web    *bridge.WebHost
	client *api.Client
	store  *state.Store

	mu             sync.Mutex
	releasedForURL string
	reloadCount    uint64

	// Overridable hooks for deterministic headless ui.NewTester tests.
	openExternalFn func(string, ui.Services) error
	openPathFn     func(string) error
}

// New constructs a Host bound to web, client, and store.
// A nil web host is initialized to a fresh bridge.NewWebHost().
func New(web *bridge.WebHost, client *api.Client, store *state.Store) *Host {
	if web == nil {
		web = bridge.NewWebHost()
	}
	return &Host{
		web:            web,
		client:         client,
		store:          store,
		openExternalFn: bridge.OpenExternal,
		openPathFn:     bridge.OpenPath,
	}
}

// WebHost returns the underlying lazy bridge.WebHost.
func (h *Host) WebHost() *bridge.WebHost {
	if h == nil {
		return nil
	}
	return h.web
}

// EvalJS evaluates JavaScript inside the active embedded WebView page, if any.
func (h *Host) EvalJS(ctx context.Context, code string) (any, error) {
	if h == nil || h.web == nil {
		return nil, bridge.ErrWebViewUnsupported
	}
	return h.web.EvalJS(ctx, code)
}

// Release immediately releases any active embedded WebView process held by Host.
func (h *Host) Release() {
	if h == nil {
		return
	}
	if h.web != nil {
		h.web.Release()
	}
	h.mu.Lock()
	h.releasedForURL = ""
	h.mu.Unlock()
}

// ResolveTargetURL resolves relative backend routes (/im-bridge?embed=1,
// /studio?embed=1, /web-sentinel?embed=1, /colab-compute?embed=1,
// /noosphere/voice?embed=1, /ext-page/..., /sidecar-preview/..., /api/v1/...)
// through client.ResolveURL, synchronizes embed=1&theme=dark|light for backend
// SPA plugin pages, and attaches the Astrorder session token ONLY when the
// target points to the configured backend origin (never leaking tokens to
// third-party origins).
func (h *Host) ResolveTargetURL(spec ViewerSpec) string {
	return h.resolveTargetURL(spec, h.storeDark())
}

func (h *Host) resolveTargetURL(spec ViewerSpec, dark bool) string {
	raw := strings.TrimSpace(spec.TargetURL)
	if raw == "" && strings.TrimSpace(spec.PluginID) != "" {
		pageID := strings.TrimSpace(spec.PageID)
		if pageID == "" {
			pageID = strings.TrimSpace(spec.PluginID)
		}
		raw = "/ext-page/" + url.PathEscape(strings.TrimSpace(spec.PluginID)) + "/" + url.PathEscape(pageID)
	}
	if raw == "" {
		return ""
	}

	resolved := raw
	var baseURL, token string
	if h != nil && h.client != nil {
		baseURL, token = h.client.Endpoint()
		resolved = h.client.ResolveURL(raw)
	}

	if isBackendOrigin(resolved, baseURL) {
		if shouldAppendEmbedThemeParams(spec, resolved) {
			resolved = ensureEmbedAndThemeQuery(resolved, dark)
		}
		if token != "" {
			if h != nil && h.web != nil && baseURL != "" {
				h.web.SetAuthCookie(baseURL, token)
			}
			resolved = appendQueryTokenIfMissing(resolved, token)
		}
	}
	return resolved
}

func (h *Host) storeDark() bool {
	if h == nil || h.store == nil {
		return false
	}
	var dark bool
	h.store.Read(func(st *state.State) {
		dark = st.Dark
	})
	return dark
}

// View renders the Braun ET66 plugin/document viewer shell:
//   - Top toolbar: icon + Title + Subtitle + mode pill ("内嵌视图"/"外部打开"),
//     "刷新", "浏览器打开", "默认应用打开" (when LocalPath != ""), "释放视图" / "关闭".
//   - Main viewport: lazy bridge.WebHost.Render when supported, or rich Braun
//     fallback card with metadata and direct launch buttons.
func (h *Host) View(c *ui.Context, spec ViewerSpec, onClose func()) {
	if h == nil || c == nil {
		return
	}

	dark := h.isDark(c)
	pal := theme.For(dark)
	svc := c.Services()
	availW, _ := c.Size()
	compact := spec.Compact || (availW > 0 && availW < 760)

	title := effectiveTitle(spec)
	subtitle := effectiveSubtitle(spec)
	iconName := strings.TrimSpace(spec.IconName)
	if iconName == "" {
		iconName = KindIconName(spec.Kind)
	}
	localPath := strings.TrimSpace(spec.LocalPath)
	resolvedURL := h.resolveTargetURL(spec, dark)
	externalURL := stripEmbedQuery(resolvedURL)
	embedded := h.web != nil && h.web.Supported()

	h.mu.Lock()
	manuallyReleased := h.releasedForURL != "" && h.releasedForURL == resolvedURL
	if h.releasedForURL != "" && h.releasedForURL != resolvedURL {
		// Navigated to a different spec: re-arm embedded view automatically.
		h.releasedForURL = ""
		manuallyReleased = false
	}
	h.mu.Unlock()

	if h.web != nil {
		h.web.SetFallbackMeta(title, subtitle, localPath)
	}

	ui.Column(c).
		Key("plugins-host-root").
		Fill().
		Background(pal.CanvasBg).
		Children(func() {
			// --- Top Braun ET66 Toolbar ---
			// When hosted inside Sidecar with HideToolbar=true and live embedded WebView2,
			// omit the redundant wrapper bar completely so the viewer sits flush under the
			// Sidecar tab pill with zero stacked headers.
			if !(spec.HideToolbar && embedded && !manuallyReleased) {
				h.renderToolbar(c, pal, svc, spec, title, subtitle, iconName, resolvedURL, externalURL, localPath, embedded, manuallyReleased, compact, onClose)
			}

			// --- Main Viewport ---
			ui.Column(c).
				Key("plugins-host-stage").
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					if embedded && !manuallyReleased {
						h.web.Render(c, resolvedURL, bridge.BackgroundCSS(dark))
						return
					}

					fbSubtitle := fallbackExplanation(spec, embedded, manuallyReleased)
					modeBadge := ""
					var onRetry func()
					if embedded && manuallyReleased {
						modeBadge = "视图已释放"
						onRetry = func() {
							h.mu.Lock()
							h.releasedForURL = ""
							h.mu.Unlock()
							svc.Invalidate()
						}
					}

					bridge.RenderFallbackCard(c, bridge.FallbackOptions{
						Title:      title,
						Subtitle:   fbSubtitle,
						URL:        externalURL,
						LocalPath:  localPath,
						ModeBadge:  modeBadge,
						IconName:   iconName,
						MetaPills:  buildMetaPills(spec),
						Dark:       dark,
						OnRetry:    onRetry,
						OnOpenURL:  func(u string) { h.openExternal(u, svc) },
						OnOpenPath: func(p string) { h.openPath(p) },
					})
				})
		})
}

func (h *Host) renderToolbar(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	spec ViewerSpec,
	title, subtitle, iconName, resolvedURL, externalURL, localPath string,
	embedded, manuallyReleased, compact bool,
	onClose func(),
) {
	tbHeight := toolbarHeight
	padX := float32(12)
	gap := float32(6)
	if compact {
		tbHeight = compactToolbarHeight
		padX = 8
		gap = 4
	}

	ui.Row(c).
		Key("plugins-host-toolbar").
		FillWidth().
		Height(tbHeight).
		Padding(0, padX).
		Gap(gap).
		AlignItems(ui.Center).
		Background(pal.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Mode pill metadata ("内嵌视图" / "外部打开").
			modeLabel := "外部打开"
			modeBg := pal.WellBg
			modeInk := pal.Muted
			dotColor := pal.Amber
			if embedded && !manuallyReleased {
				modeLabel = "内嵌视图"
				modeBg = pal.EmeraldSoft
				modeInk = pal.Emerald
				dotColor = pal.Emerald
			}

			// Left cluster: sleek single-line compact bar (34px) in narrow/sidecar viewports,
			// or full 48px Braun header with icon badge + title/subtitle + mode pill on desktop.
			leftGap := float32(8)
			if compact {
				leftGap = 6
			}
			ui.Row(c).
				Grow(1).
				MinWidth(0).
				Gap(leftGap).
				AlignItems(ui.Center).
				Children(func() {
					if compact {
						if svg := theme.Icon(iconName); svg != nil {
							ui.Icon(c, svg).FontSize(13.5).TextColor(pal.Orange).Shrink(0)
						}
						ui.Text(c, title).
							FontSize(12).
							Bold().
							TextColor(pal.Ink).
							SingleLine().
							Ellipsis("…").
							Grow(1).
							MinWidth(0)
						ui.Row(c).
							Key("plugins-host-mode-pill").
							Height(20).
							Padding(0, 6).
							Gap(4).
							AlignItems(ui.Center).
							Radius(10).
							Background(modeBg).
							Border(1, pal.Border).
							Label(modeLabel).
							Shrink(0).
							Children(func() {
								theme.StatusDot(c, dotColor, 5.5)
								ui.Text(c, modeLabel).FontSize(10.5).Bold().TextColor(modeInk).NoWrap()
							})
						return
					}

					ui.Box(c).
						Size(28, 28).
						Radius(7).
						Background(pal.OrangeSoft).
						Center().
						Shrink(0).
						Children(func() {
							if svg := theme.Icon(iconName); svg != nil {
								ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange)
							}
						})

					ui.Column(c).
						Grow(1).
						MinWidth(60).
						Gap(1).
						Children(func() {
							ui.Text(c, title).
								FontSize(13).
								Bold().
								TextColor(pal.Ink).
								SingleLine().
								Ellipsis("…")
							if subtitle != "" {
								ui.Text(c, subtitle).
									FontSize(11).
									TextColor(pal.Muted).
									SingleLine().
									Ellipsis("…")
							}
						})

					ui.Row(c).
						Key("plugins-host-mode-pill").
						Height(22).
						Padding(0, 8).
						Gap(5).
						AlignItems(ui.Center).
						Radius(11).
						Background(modeBg).
						Border(1, pal.Border).
						Label(modeLabel).
						Shrink(0).
						Children(func() {
							theme.StatusDot(c, dotColor, 6)
							ui.Text(c, modeLabel).FontSize(11).Bold().TextColor(modeInk).NoWrap()
						})
				})

			// Right action cluster.
			ui.Row(c).
				Gap(gap).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					// 刷新
					refreshBtn := toolbarKeycap(c, pal, "refresh", "刷新", "刷新当前视图", compact, false)
					if refreshBtn.Clicked() {
						h.handleRefresh(resolvedURL, svc)
					}

					// 浏览器打开
					browserDisabled := externalURL == ""
					browserBtn := toolbarKeycap(c, pal, "external-link", "浏览器打开", "在系统浏览器中打开", compact, browserDisabled)
					if !browserDisabled && browserBtn.Clicked() {
						h.openExternal(externalURL, svc)
					}

					// 默认应用打开 (only when LocalPath != "")
					if localPath != "" {
						appBtn := toolbarKeycap(c, pal, "folder-open", "默认应用打开", "使用系统默认应用打开本地文件", compact, false)
						if appBtn.Clicked() {
							h.openPath(localPath)
						}
					}

					// 释放视图 & 关闭 (hidden when hosted inside a closable Sidecar tab whose top × closes & releases)
					if !spec.HideCloseButtons {
						if embedded && !manuallyReleased {
							releaseBtn := toolbarKeycap(c, pal, "x-circle", "释放视图", "立即释放内嵌 WebView 进程内存", compact, false)
							if releaseBtn.Clicked() {
								h.mu.Lock()
								h.releasedForURL = resolvedURL
								h.mu.Unlock()
								if h.web != nil {
									h.web.Release()
								}
								h.pushToast("已释放内嵌视图进程", state.ToastInfo)
								svc.Invalidate()
							}
						}

						closeLabel := "关闭"
						closeTip := "释放视图并关闭"
						if onClose == nil && !embedded {
							closeLabel = "释放视图"
							closeTip = "释放视图状态"
						}
						closeBtn := toolbarKeycap(c, pal, "x", closeLabel, closeTip, compact, false)
						if closeBtn.Clicked() {
							h.Release()
							if onClose != nil {
								onClose()
							}
							svc.Invalidate()
						}
					}
				})
		})
}

func toolbarKeycap(c *ui.Context, pal theme.Palette, iconName, label, tooltip string, compact, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Ink
	border := pal.Border
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
	}
	btnH := float32(28)
	padX := float32(9)
	radius := float32(7)
	iconSz := float32(13)
	if compact {
		btnH = 24
		padX = 6
		radius = 6
		iconSz = 12.5
	}
	el := ui.Row(c).
		Key("plugins-host-btn-"+label).
		Height(btnH).
		Padding(0, padX).
		Gap(5).
		AlignItems(ui.Center).
		Radius(radius).
		Background(bg).
		Border(1, border).
		Label(label).
		Tooltip(tooltip).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		el.Cursor(ui.CursorPointer)
		if el.Hovered() {
			el.Background(pal.CardHover).Border(1, pal.BorderStrong)
		}
	}
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(c, svg).FontSize(iconSz).TextColor(fg)
		}
		if !compact {
			ui.Text(c, label).FontSize(12).TextColor(fg).NoWrap()
		}
	})
	return el
}

func (h *Host) handleRefresh(resolvedURL string, svc ui.Services) {
	h.mu.Lock()
	h.reloadCount++
	h.releasedForURL = ""
	h.mu.Unlock()

	if h.web != nil && h.web.Supported() {
		if err := h.web.Reload(); err != nil && err != bridge.ErrWebViewUnsupported {
			h.pushToast("刷新视图失败: "+err.Error(), state.ToastWarning)
		}
	} else if resolvedURL != "" {
		h.pushToast("已刷新视图信息", state.ToastInfo)
	}
	svc.Invalidate()
}

func (h *Host) openExternal(targetURL string, svc ui.Services) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return
	}
	h.mu.Lock()
	fn := h.openExternalFn
	h.mu.Unlock()
	if fn == nil {
		fn = bridge.OpenExternal
	}
	if err := fn(targetURL, svc); err != nil {
		h.pushToast("无法在浏览器中打开: "+err.Error(), state.ToastWarning)
	}
}

func (h *Host) openPath(localPath string) {
	localPath = strings.TrimSpace(localPath)
	if localPath == "" {
		return
	}
	h.mu.Lock()
	fn := h.openPathFn
	h.mu.Unlock()
	if fn == nil {
		fn = bridge.OpenPath
	}
	if err := fn(localPath); err != nil {
		h.pushToast("无法用默认应用打开: "+err.Error(), state.ToastWarning)
	}
}

func (h *Host) pushToast(msg string, kind state.ToastKind) {
	if h != nil && h.store != nil {
		h.store.PushToast(msg, kind, 3*time.Second)
	}
}

// OpenSpecExternal opens spec's resolved URL (without embed=1) in the system browser.
func (h *Host) OpenSpecExternal(spec ViewerSpec, svc ui.Services) {
	if h == nil {
		return
	}
	u := stripEmbedQuery(h.resolveTargetURL(spec, h.storeDark()))
	if u != "" {
		h.openExternal(u, svc)
	}
}

// OpenSpecPath opens spec's LocalPath using the OS default application.
func (h *Host) OpenSpecPath(spec ViewerSpec) {
	if h == nil {
		return
	}
	if lp := strings.TrimSpace(spec.LocalPath); lp != "" {
		h.openPath(lp)
	}
}

func (h *Host) isDark(c *ui.Context) bool {
	if h != nil && h.store != nil {
		var dark bool
		h.store.Read(func(st *state.State) {
			dark = st.Dark
		})
		return dark
	}
	if c != nil && c.Theme() != nil {
		return c.Theme().Dark
	}
	return false
}

func effectiveTitle(spec ViewerSpec) string {
	if t := strings.TrimSpace(spec.Title); t != "" {
		return t
	}
	if p := strings.TrimSpace(spec.PluginID); p != "" {
		return p
	}
	if spec.Kind != "" {
		return KindDisplayLabel(spec.Kind)
	}
	return "扩展插件视图"
}

func effectiveSubtitle(spec ViewerSpec) string {
	if s := strings.TrimSpace(spec.Subtitle); s != "" {
		return s
	}
	if pid := strings.TrimSpace(spec.PluginID); pid != "" {
		if pg := strings.TrimSpace(spec.PageID); pg != "" && pg != pid {
			return pid + " / " + pg
		}
		return pid
	}
	if spec.Kind != "" {
		return KindDisplayLabel(spec.Kind)
	}
	return ""
}

func fallbackExplanation(spec ViewerSpec, embedded, manuallyReleased bool) string {
	if embedded && manuallyReleased {
		return "内嵌 WebView 进程已主动释放（当前 0 浏览器内核内存占用）。点击「重试内嵌加载」可随时按需重新加载，或直接在系统浏览器中打开。"
	}
	kindLabel := KindDisplayLabel(spec.Kind)
	if spec.Kind == KindDBX {
		return "DBX 数据库工作台通过 Astrorder 同源代理 (/api/v1/plugins/dbx/) 提供完整 SQL 编辑器与数据表管理。当前模式未挂载内嵌 WebView，可点击下方按钮在浏览器中直接打开。"
	}
	if spec.Kind == KindWebPlugin {
		return "该低频插件页按需挂载原版 Web 插件界面，切回会话后自动释放 WebView2 内存。当前环境未启用内嵌 WebView，可直接点击下方「在浏览器中打开」访问完整页面。"
	}
	if strings.TrimSpace(spec.LocalPath) != "" {
		return kindLabel + " 属于重型交互视图，当前模式保持零内嵌浏览器内核开销。你可以直接点击下方按钮在系统浏览器中完整预览，或用本机默认应用打开编辑。"
	}
	return kindLabel + " 属于动态 Web 插件视图，当前模式保持零内嵌浏览器内核开销。点击下方「在浏览器中打开」即可免登访问完整交互页面。"
}

func buildMetaPills(spec ViewerSpec) []bridge.FallbackMetaPill {
	var pills []bridge.FallbackMetaPill
	if strings.TrimSpace(spec.Kind) != "" {
		pills = append(pills, bridge.FallbackMetaPill{
			Label: "类型",
			Value: KindDisplayLabel(spec.Kind),
		})
	}
	if pid := strings.TrimSpace(spec.PluginID); pid != "" {
		pills = append(pills, bridge.FallbackMetaPill{
			Label: "插件",
			Value: pid,
		})
	}
	if pg := strings.TrimSpace(spec.PageID); pg != "" && pg != strings.TrimSpace(spec.PluginID) {
		pills = append(pills, bridge.FallbackMetaPill{
			Label: "页面",
			Value: pg,
		})
	}
	return pills
}

func isBackendOrigin(resolvedURL, baseURL string) bool {
	u, err := url.Parse(resolvedURL)
	if err != nil {
		return false
	}
	// Relative backend URL (e.g. WASM same-origin mode where baseURL == "").
	if u.Scheme == "" && u.Host == "" {
		return strings.HasPrefix(u.Path, "/")
	}
	if strings.TrimSpace(baseURL) == "" {
		return false
	}
	b, err := url.Parse(baseURL)
	if err != nil || b.Scheme == "" || b.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, b.Scheme) && strings.EqualFold(u.Host, b.Host)
}

func appendQueryTokenIfMissing(rawURL, token string) string {
	if strings.TrimSpace(token) == "" {
		return rawURL
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := parsed.Query()
	if q.Has("token") || q.Has("ticket") {
		return rawURL
	}
	q.Set("token", token)
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

func shouldAppendEmbedThemeParams(spec ViewerSpec, resolvedURL string) bool {
	parsed, err := url.Parse(resolvedURL)
	if err != nil {
		return false
	}
	p := parsed.Path
	if strings.HasPrefix(p, "/api/") || p == "/api" || strings.HasPrefix(p, "/sidecar-preview") {
		return false
	}
	switch spec.Kind {
	case KindWebPlugin, KindExtPage, KindDrawIO, KindExcalidraw, KindThree:
		return true
	}
	q := parsed.Query()
	return q.Get("embed") == "1" || strings.EqualFold(q.Get("embed"), "true")
}

func ensureEmbedAndThemeQuery(rawURL string, dark bool) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := parsed.Query()
	if !q.Has("embed") {
		q.Set("embed", "1")
	}
	if dark {
		q.Set("theme", "dark")
	} else {
		q.Set("theme", "light")
	}
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

func stripEmbedQuery(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := parsed.Query()
	if !q.Has("embed") {
		return rawURL
	}
	q.Del("embed")
	parsed.RawQuery = q.Encode()
	return parsed.String()
}
