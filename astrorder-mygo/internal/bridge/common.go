// Package bridge provides the lazy, on-demand native WebView host bridge for
// Astrorder MyGo (Option 2A hybrid architecture).
//
// In standard desktop builds (`!js && !mygo_nowebview`), WebHost creates ZERO
// WebView2 / WebKit processes at startup and instantiates a single *mygo.WebView
// lazily on first Ensure / Render call, reusing and navigating it across heavy
// views and immediately destroying it via Release() when closed.
//
// In zero-WebView2 desktop builds (`-tags=mygo_nowebview`), browser WASM builds
// (`GOOS=js`), and headless ui.NewTester unit tests (where no live *mygo.Window
// is attached), WebHost cleanly falls back to a crisp Braun ET66 external-open
// card with zero WebView2 runtime dependencies.
package bridge

import (
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

var (
	// ErrWebViewUnsupported is returned when embedded WebView is disabled at compile
	// time (`js` or `mygo_nowebview`) or unavailable on the host OS.
	ErrWebViewUnsupported = errors.New("bridge: embedded webview is not available in this build or environment")
	// ErrNoWindow is returned when Ensure is called before SetWindow attaches a live window.
	ErrNoWindow = errors.New("bridge: no mygo window attached to WebHost")
	// ErrEmptyURL is returned when Ensure is called with an empty target URL.
	ErrEmptyURL = errors.New("bridge: target URL is empty")
)

// FallbackMetaPill represents a small key/value metadata chip rendered on the
// Braun fallback card (e.g. plugin ID, viewer kind, or file category).
type FallbackMetaPill struct {
	Label string
	Value string
}

// FallbackOptions configures the crisp Braun ET66 fallback card rendered when
// embedded WebView is unavailable, disabled, released, or running headless.
type FallbackOptions struct {
	Title      string
	Subtitle   string
	URL        string
	LocalPath  string
	Reason     string
	ModeBadge  string
	IconName   string
	MetaPills  []FallbackMetaPill
	Dark       bool
	OnRetry    func()
	OnOpenURL  func(targetURL string)
	OnOpenPath func(localPath string)
}

// BackgroundCSS returns the exact Braun ET66 canvas hex color for Light or Dark mode.
func BackgroundCSS(dark bool) string {
	if dark {
		return "#131416"
	}
	return "#F5F4F0"
}

// LightDarkBackgroundCSS returns a CSS light-dark() color expression matching the
// Braun ET66 workbench canvas in both appearances.
func LightDarkBackgroundCSS() string {
	return "light-dark(#F5F4F0, #131416)"
}

// RedactURLForDisplay scrubs sensitive authentication query parameters (token,
// ticket, access_token, secret, key) before displaying a URL in the UI.
func RedactURLForDisplay(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := parsed.Query()
	changed := false
	for _, sensitive := range []string{"token", "ticket", "access_token", "secret", "api_key", "key"} {
		if q.Has(sensitive) {
			q.Set(sensitive, "***")
			changed = true
		}
	}
	if !changed {
		return rawURL
	}
	parsed.RawQuery = strings.ReplaceAll(q.Encode(), "%2A%2A%2A", "***")
	return parsed.String()
}

type uiRevSub struct {
	ctx *ui.Context
	rev *ui.Signal[uint64]
}

// uiSubHub fans out cross-goroutine state mutations to mounted MyGo 1.0 views
// via c.Post so signal writes always occur safely on the UI thread.
type uiSubHub struct {
	mu     sync.Mutex
	nextID uint64
	subs   map[uint64]uiRevSub
}

func (h *uiSubHub) subscribe(c *ui.Context, rev *ui.Signal[uint64]) func() {
	if h == nil || c == nil || rev == nil {
		return func() {}
	}
	h.mu.Lock()
	if h.subs == nil {
		h.subs = make(map[uint64]uiRevSub)
	}
	h.nextID++
	id := h.nextID
	h.subs[id] = uiRevSub{ctx: c, rev: rev}
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.subs, id)
		h.mu.Unlock()
	}
}

func (h *uiSubHub) notify() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if len(h.subs) == 0 {
		h.mu.Unlock()
		return
	}
	list := make([]uiRevSub, 0, len(h.subs))
	for _, sub := range h.subs {
		list = append(list, sub)
	}
	h.mu.Unlock()
	for _, sub := range list {
		sub := sub
		sub.ctx.Post(func() {
			sub.rev.Update(func(v uint64) uint64 { return v + 1 })
		})
	}
}

// OpenExternal opens targetURL in the user's system browser via mygo.Shell.OpenExternal
// (or synchronously via window.open with popup-blocker detection in browser WASM builds).
// In headless ui.NewTester environments where mygo.App is not started, it falls back
// gracefully to c.OpenURL without blocking or panicking.
func OpenExternal(targetURL string, c *ui.Context) (err error) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return ErrEmptyURL
	}
	return openExternalPlatform(targetURL, c)
}

// OpenPath opens localPath in the OS default application via mygo.Shell.OpenPath.
// On GOOS=js (browser WASM) or unstarted headless test loops, it returns a descriptive
// error immediately without blocking or panicking.
func OpenPath(localPath string) (err error) {
	localPath = strings.TrimSpace(localPath)
	if localPath == "" {
		return errors.New("bridge: local path is empty")
	}
	if runtime.GOOS == "js" {
		return errors.New("浏览器模式不支持直接调用系统默认应用打开本地路径")
	}
	if !mygo.App.IsReady() {
		return errors.New("bridge: mygo app loop is not active")
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("bridge: OpenPath unavailable: %v", r)
		}
	}()
	return mygo.Shell.OpenPath(localPath)
}

func defaultFallbackModeBadge() string {
	if runtime.GOOS == "js" {
		return "浏览器 WASM"
	}
	if !HybridBuild {
		return "纯原生模式"
	}
	return "外部打开"
}

func defaultFallbackSubtitle() string {
	if runtime.GOOS == "js" {
		return "浏览器模式下无法嵌套本地 WebView，可直接在系统浏览器新标签页中打开完整交互视图。"
	}
	if !HybridBuild {
		return "当前为纯原生零 WebView2 构建（0 浏览器内核内存占用），可通过系统浏览器或默认应用打开重型文档与插件页面。"
	}
	return "当前未挂载原生内嵌 WebView 宿主，可通过系统浏览器或默认应用直接打开此视图。"
}

// RenderFallbackCard draws a crisp Braun ET66 fallback card with metadata, status
// explanation, "在浏览器中打开" (mygo.Shell.OpenExternal), and "用系统默认应用打开"
// (mygo.Shell.OpenPath) actions.
func RenderFallbackCard(opts FallbackOptions) {
	c := ui.Current()
	if c == nil {
		return
	}
	pal := theme.For(opts.Dark)

	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "外部 Web 视图"
	}
	subtitle := strings.TrimSpace(opts.Subtitle)
	if subtitle == "" {
		subtitle = defaultFallbackSubtitle()
	}
	modeBadge := strings.TrimSpace(opts.ModeBadge)
	if modeBadge == "" {
		modeBadge = defaultFallbackModeBadge()
	}
	iconName := strings.TrimSpace(opts.IconName)
	if iconName == "" {
		iconName = "layers"
	}

	targetURL := strings.TrimSpace(opts.URL)
	displayURL := RedactURLForDisplay(targetURL)
	localPath := strings.TrimSpace(opts.LocalPath)
	reason := strings.TrimSpace(opts.Reason)

	openURL := opts.OnOpenURL
	if openURL == nil {
		openURL = func(u string) { _ = OpenExternal(u, c) }
	}
	openPath := opts.OnOpenPath
	if openPath == nil {
		openPath = func(p string) { _ = OpenPath(p) }
	}

	ui.Column().
		Key("bridge-fallback-canvas").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Background(pal.CanvasBg)).
		Children(func() {
			ui.Column().
				Key("bridge-fallback-card").
				Style(s.Width(s.Fill), s.MaxWidth(540), s.Padding(22), s.Gap(14), s.Radius(12), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					// Header row: icon badge + title + mode pill.
					ui.Row().
						Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).
						Children(func() {
							ui.Box().
								Style(s.Width(34), s.Height(34), s.Radius(9), s.Background(pal.OrangeSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
								Children(func() {
									if svg := theme.Icon(iconName); svg != nil {
										ui.Icon(svg).Style(s.FontSize(17), s.TextColor(pal.Orange))
									}
								})

							ui.Column().
								Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).
								Children(func() {
									ui.Text(title).
										Style(s.FontSize(15.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
									ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
										theme.StatusDot(pal.Amber, 6)
										ui.Text(modeBadge).
											Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoWrap(true))
									})
								})
						})

					// Explanation text.
					ui.Text(subtitle).
						Style(s.FontSize(13), s.LineHeight(1.55), s.TextColor(pal.Muted))

					// Optional metadata chips.
					if len(opts.MetaPills) > 0 {
						ui.Row().
							Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).
							Children(func() {
								for i, pill := range opts.MetaPills {
									if strings.TrimSpace(pill.Value) == "" {
										continue
									}
									ui.Row().Key(fmt.Sprintf("meta-pill-%d", i)).
										Style(s.Height(24), s.Padding(0, 8), s.Gap(5), s.Align(s.Center), s.Radius(6), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
										Children(func() {
											if pill.Label != "" {
												ui.Text(pill.Label).Style(s.FontSize(11), s.TextColor(pal.Subtle), s.NoWrap(true))
											}
											ui.Text(pill.Value).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Ink), s.NoWrap(true))
										})
								}
							})
					}

					// Target URL & LocalPath info well.
					if displayURL != "" || localPath != "" {
						ui.Column().
							Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(6), s.Radius(8), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
							Children(func() {
								if displayURL != "" {
									ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
										ui.Text("地址").Style(s.FontSize(11), s.TextColor(pal.Subtle), s.NoWrap(true), s.NoShrink(true))
										ui.Text(displayURL).
											Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Muted), s.Grow(1), s.MinWidth(0)).
											TruncateMiddle()
									})
								}
								if localPath != "" {
									ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
										ui.Text("路径").Style(s.FontSize(11), s.TextColor(pal.Subtle), s.NoWrap(true), s.NoShrink(true))
										ui.Text(localPath).
											Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Muted), s.Grow(1), s.MinWidth(0)).
											TruncateMiddle()
									})
								}
							})
					}

					// Optional error / diagnostic reason banner.
					if reason != "" {
						ui.Row().
							Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(pal.AmberSoft), s.BorderWidth(1), s.BorderColor(pal.Amber)).
							Children(func() {
								if svg := theme.Icon("alert-triangle"); svg != nil {
									ui.Icon(svg).Style(s.FontSize(14), s.TextColor(pal.Amber), s.NoShrink(true))
								}
								ui.Text(reason).
									Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
							})
					}

					// Action buttons row.
					ui.Row().
						Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).
						Children(func() {
							browserDisabled := targetURL == ""
							browserBtn := renderFallbackPrimaryButton(pal, "external-link", "在浏览器中打开", browserDisabled)
							if !browserDisabled {
								browserBtn.OnClick(func() {
									openURL(targetURL)
								})
							}

							appDisabled := localPath == "" || runtime.GOOS == "js"
							appBtn := renderFallbackSecondaryButton(pal, "folder-open", "用系统默认应用打开", appDisabled)
							if !appDisabled {
								appBtn.OnClick(func() {
									openPath(localPath)
								})
							}

							if opts.OnRetry != nil {
								retryBtn := renderFallbackSecondaryButton(pal, "refresh", "重试内嵌加载", false)
								retryBtn.OnClick(func() {
									opts.OnRetry()
								})
							}
						})
				})
		})
}

func renderFallbackPrimaryButton(pal theme.Palette, iconName, label string, disabled bool) ui.Element {
	bg := pal.SubmitBg
	fg := pal.SubmitInk
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
	}
	attrs := []s.Attr{
		s.Height(34),
		s.Padding(0, 14),
		s.Gap(6),
		s.Align(s.Center),
		s.Radius(8),
		s.Background(bg),
		s.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(pal.Orange)),
		)
	}
	el := ui.Row().
		Key("bridge-btn-" + label).
		Style(attrs...).
		Label(label).
		Disabled(disabled)
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(s.FontSize(14), s.TextColor(fg))
		}
		ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(fg), s.NoWrap(true))
	})
	return el
}

func renderFallbackSecondaryButton(pal theme.Palette, iconName, label string, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Ink
	border := pal.Border
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
	}
	attrs := []s.Attr{
		s.Height(34),
		s.Padding(0, 12),
		s.Gap(6),
		s.Align(s.Center),
		s.Radius(8),
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(border),
		s.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(pal.CardHover), s.BorderWidth(1), s.BorderColor(pal.BorderStrong)),
		)
	}
	el := ui.Row().
		Key("bridge-btn-" + label).
		Style(attrs...).
		Label(label).
		Disabled(disabled)
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(s.FontSize(14), s.TextColor(fg))
		}
		ui.Text(label).Style(s.FontSize(12.5), s.TextColor(fg), s.NoWrap(true))
	})
	return el
}
