package plugins_host

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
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
	rev    *state.LocalRev

	mu             sync.Mutex
	releasedForURL string
	reloadCount    uint64

	// Overridable hooks for deterministic headless ui.NewTester tests.
	openExternalFn func(string, *ui.Context) error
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
		rev:            state.NewLocalRev(),
		openExternalFn: bridge.OpenExternal,
		openPathFn:     bridge.OpenPath,
	}
}

func (h *Host) localRev() *state.LocalRev {
	h.mu.Lock()
	if h.rev == nil {
		h.rev = state.NewLocalRev()
	}
	r := h.rev
	h.mu.Unlock()
	return r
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
func (h *Host) View(spec ViewerSpec, onClose func()) {
	c := ui.Current()
	if h == nil || c == nil {
		return
	}
	rev := h.localRev()
	rev.BindUIContext(c)
	if h.store != nil {
		h.store.BindUIContext(c)
	}

	sizeReader := c.Size()
	compactMemo := ui.NewMemo(func() bool {
		if spec.Compact {
			return true
		}
		availW := sizeReader.Get().Width
		return availW > 0 && availW < 760
	})

	ui.Dynamic(func() {
		_ = rev.Sig().Get()
		dark := h.isDark(c)
		pal := theme.For(dark)
		compact := compactMemo.Get()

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

		ui.Column().
			Key("plugins-host-root").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.CanvasBg)).
			Children(func() {
				// --- Top Braun ET66 Toolbar ---
				// When hosted inside Sidecar with HideToolbar=true and live embedded WebView2,
				// omit the redundant wrapper bar completely so the viewer sits flush under the
				// Sidecar tab pill with zero stacked headers.
				if !(spec.HideToolbar && embedded && !manuallyReleased) {
					h.renderToolbar(pal, c, rev, spec, title, subtitle, iconName, resolvedURL, externalURL, localPath, embedded, manuallyReleased, compact, onClose)
				}

				// --- Main Viewport ---
				ui.Column().
					Key("plugins-host-stage").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						if embedded && !manuallyReleased {
							h.web.Render(resolvedURL, bridge.BackgroundCSS(dark))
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
								rev.Bump()
							}
						}

						bridge.RenderFallbackCard(bridge.FallbackOptions{
							Title:      title,
							Subtitle:   fbSubtitle,
							URL:        externalURL,
							LocalPath:  localPath,
							ModeBadge:  modeBadge,
							IconName:   iconName,
							MetaPills:  buildMetaPills(spec),
							Dark:       dark,
							OnRetry:    onRetry,
							OnOpenURL:  func(u string) { h.openExternal(u, c) },
							OnOpenPath: func(p string) { h.openPath(p) },
						})
					})
			})
	})
}

func (h *Host) renderToolbar(
	pal theme.Palette,
	c *ui.Context,
	rev *state.LocalRev,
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

	ui.Row().
		Key("plugins-host-toolbar").
		Style(
			style.Width(style.Fill),
			style.Height(tbHeight),
			style.Padding(0, padX),
			style.Gap(gap),
			style.Align(style.Center),
			style.Background(pal.SidebarBg),
			style.BorderColor(pal.Border),
			style.NoShrink(true),
			style.BorderWidth(0, 0, 1, 0),
		).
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
			ui.Row().
				Style(style.Grow(1), style.MinWidth(0), style.Gap(leftGap), style.Align(style.Center)).
				Children(func() {
					if compact {
						if svg := theme.Icon(iconName); svg != nil {
							ui.Icon(svg).Style(style.FontSize(13.5), style.TextColor(pal.Orange), style.NoShrink(true))
						}
						ui.Text(title).
							Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						ui.Row().
							Key("plugins-host-mode-pill").
							Style(style.Height(20), style.Padding(0, 6), style.Gap(4), style.Align(style.Center), style.Radius(10), style.Background(modeBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
							Label(modeLabel).
							Children(func() {
								theme.StatusDot(dotColor, 5.5)
								ui.Text(modeLabel).Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(modeInk), style.NoWrap(true))
							})
						return
					}

					ui.Box().
						Style(style.Width(28), style.Height(28), style.Radius(7), style.Background(pal.OrangeSoft), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							if svg := theme.Icon(iconName); svg != nil {
								ui.Icon(svg).Style(style.FontSize(14), style.TextColor(pal.Orange))
							}
						})

					ui.Column().
						Style(style.Grow(1), style.MinWidth(60), style.Gap(1)).
						Children(func() {
							ui.Text(title).
								Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
							if subtitle != "" {
								ui.Text(subtitle).
									Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
						})

					ui.Row().
						Key("plugins-host-mode-pill").
						Style(style.Height(22), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(11), style.Background(modeBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
						Label(modeLabel).
						Children(func() {
							theme.StatusDot(dotColor, 6)
							ui.Text(modeLabel).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(modeInk), style.NoWrap(true))
						})
				})

			// Right action cluster.
			ui.Row().
				Style(style.Gap(gap), style.Align(style.Center), style.NoShrink(true)).
				Children(func() {
					// 刷新
					refreshBtn := toolbarKeycap(pal, "refresh", "刷新", "刷新当前视图", compact, false)
					refreshBtn.OnClick(func() {
						h.handleRefresh(resolvedURL, rev)
					})

					// 浏览器打开
					browserDisabled := externalURL == ""
					browserBtn := toolbarKeycap(pal, "external-link", "浏览器打开", "在系统浏览器中打开", compact, browserDisabled)
					if !browserDisabled {
						browserBtn.OnClick(func() {
							h.openExternal(externalURL, c)
						})
					}

					// 默认应用打开 (only when LocalPath != "")
					if localPath != "" {
						appBtn := toolbarKeycap(pal, "folder-open", "默认应用打开", "使用系统默认应用打开本地文件", compact, false)
						appBtn.OnClick(func() {
							h.openPath(localPath)
						})
					}

					// 释放视图 & 关闭 (hidden when hosted inside a closable Sidecar tab whose top × closes & releases)
					if !spec.HideCloseButtons {
						if embedded && !manuallyReleased {
							releaseBtn := toolbarKeycap(pal, "x-circle", "释放视图", "立即释放内嵌 WebView 进程内存", compact, false)
							releaseBtn.OnClick(func() {
								h.mu.Lock()
								h.releasedForURL = resolvedURL
								h.mu.Unlock()
								if h.web != nil {
									h.web.Release()
								}
								h.pushToast("已释放内嵌视图进程", state.ToastInfo)
								rev.Bump()
							})
						}

						closeLabel := "关闭"
						closeTip := "释放视图并关闭"
						if onClose == nil && !embedded {
							closeLabel = "释放视图"
							closeTip = "释放视图状态"
						}
						closeBtn := toolbarKeycap(pal, "x", closeLabel, closeTip, compact, false)
						closeBtn.OnClick(func() {
							h.Release()
							if onClose != nil {
								onClose()
							}
							rev.Bump()
						})
					}
				})
		})
}

func toolbarKeycap(pal theme.Palette, iconName, label, tooltip string, compact, disabled bool) ui.Element {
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
	attrs := []style.Attr{
		style.Height(btnH),
		style.Padding(0, padX),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(radius),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
			style.Pressed(style.Background(pal.WellBg), style.BorderColor(pal.BorderStrong)),
		)
	}
	el := ui.Row().
		Key("plugins-host-btn-" + label).
		Style(attrs...).
		Role(ui.RoleButton).
		Label(label).
		Tooltip(tooltip).
		Disabled(disabled)

	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(style.FontSize(iconSz), style.TextColor(fg))
		}
		if !compact {
			ui.Text(label).Style(style.FontSize(12), style.TextColor(fg), style.NoWrap(true))
		}
	})
	return el
}

func (h *Host) handleRefresh(resolvedURL string, rev *state.LocalRev) {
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
	if rev != nil {
		rev.Bump()
	}
}

func (h *Host) openExternal(targetURL string, c *ui.Context) {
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
	if err := fn(targetURL, c); err != nil {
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
func (h *Host) OpenSpecExternal(spec ViewerSpec, c *ui.Context) {
	if h == nil {
		return
	}
	u := stripEmbedQuery(h.resolveTargetURL(spec, h.storeDark()))
	if u != "" {
		h.openExternal(u, c)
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
		return h.store.DarkSig().Get()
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
