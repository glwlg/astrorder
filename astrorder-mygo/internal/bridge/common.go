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

	"github.com/egoist/mygo"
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

// OpenExternal opens targetURL in the user's system browser via mygo.Shell.OpenExternal.
// In headless ui.NewTester environments where mygo.App is not started, it falls back
// gracefully to svc.OpenURL without blocking or panicking.
func OpenExternal(targetURL string, svc ui.Services) (err error) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return ErrEmptyURL
	}
	if !mygo.App.IsReady() {
		svc.OpenURL(targetURL)
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			svc.OpenURL(targetURL)
			err = nil
		}
	}()
	return mygo.Shell.OpenExternal(targetURL)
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
func RenderFallbackCard(c *ui.Context, opts FallbackOptions) {
	if c == nil {
		return
	}
	pal := theme.For(opts.Dark)
	svc := c.Services()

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
		openURL = func(u string) { _ = OpenExternal(u, svc) }
	}
	openPath := opts.OnOpenPath
	if openPath == nil {
		openPath = func(p string) { _ = OpenPath(p) }
	}

	ui.Column(c).
		Key("bridge-fallback-canvas").
		Fill().
		Center().
		Padding(24).
		Background(pal.CanvasBg).
		Children(func() {
			ui.Column(c).
				Key("bridge-fallback-card").
				FillWidth().
				MaxWidth(540).
				Padding(22).
				Gap(14).
				Radius(12).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Children(func() {
					// Header row: icon badge + title + mode pill.
					ui.Row(c).
						FillWidth().
						Gap(10).
						AlignItems(ui.Center).
						Children(func() {
							ui.Box(c).
								Size(34, 34).
								Radius(9).
								Background(pal.OrangeSoft).
								Center().
								Shrink(0).
								Children(func() {
									if svg := theme.Icon(iconName); svg != nil {
										ui.Icon(c, svg).FontSize(17).TextColor(pal.Orange)
									}
								})

							ui.Column(c).
								Grow(1).
								MinWidth(0).
								Gap(2).
								Children(func() {
									ui.Text(c, title).
										FontSize(15.5).
										Bold().
										TextColor(pal.Ink).
										SingleLine().
										Ellipsis("…")
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										theme.StatusDot(c, pal.Amber, 6)
										ui.Text(c, modeBadge).
											FontSize(11.5).
											TextColor(pal.Muted).
											NoWrap()
									})
								})
						})

					// Explanation text.
					ui.Text(c, subtitle).
						FontSize(13).
						LineHeight(1.55).
						TextColor(pal.Muted)

					// Optional metadata chips.
					if len(opts.MetaPills) > 0 {
						ui.Row(c).
							FillWidth().
							Wrap().
							Gap(6).
							Children(func() {
								for i, pill := range opts.MetaPills {
									if strings.TrimSpace(pill.Value) == "" {
										continue
									}
									ui.Row(c.Key(fmt.Sprintf("meta-pill-%d", i))).
										Height(24).
										Padding(0, 8).
										Gap(5).
										AlignItems(ui.Center).
										Radius(6).
										Background(pal.WellBg).
										Border(1, pal.Border).
										Children(func() {
											if pill.Label != "" {
												ui.Text(c, pill.Label).FontSize(11).TextColor(pal.Subtle).NoWrap()
											}
											ui.Text(c, pill.Value).Font("monospace").FontSize(11).TextColor(pal.Ink).NoWrap()
										})
								}
							})
					}

					// Target URL & LocalPath info well.
					if displayURL != "" || localPath != "" {
						ui.Column(c).
							FillWidth().
							Padding(10, 12).
							Gap(6).
							Radius(8).
							Background(pal.WellBg).
							Border(1, pal.Border).
							Children(func() {
								if displayURL != "" {
									ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
										ui.Text(c, "地址").FontSize(11).TextColor(pal.Subtle).NoWrap().Shrink(0)
										ui.Text(c, displayURL).
											Font("monospace").
											FontSize(11.5).
											TextColor(pal.Muted).
											Grow(1).
											MinWidth(0).
											TruncateMiddle()
									})
								}
								if localPath != "" {
									ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
										ui.Text(c, "路径").FontSize(11).TextColor(pal.Subtle).NoWrap().Shrink(0)
										ui.Text(c, localPath).
											Font("monospace").
											FontSize(11.5).
											TextColor(pal.Muted).
											Grow(1).
											MinWidth(0).
											TruncateMiddle()
									})
								}
							})
					}

					// Optional error / diagnostic reason banner.
					if reason != "" {
						ui.Row(c).
							FillWidth().
							Padding(8, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.AmberSoft).
							Border(1, pal.Amber).
							Children(func() {
								if svg := theme.Icon("alert-triangle"); svg != nil {
									ui.Icon(c, svg).FontSize(14).TextColor(pal.Amber).Shrink(0)
								}
								ui.Text(c, reason).
									FontSize(12).
									LineHeight(1.45).
									TextColor(pal.Ink).
									Grow(1).
									MinWidth(0)
							})
					}

					// Action buttons row.
					ui.Row(c).
						FillWidth().
						Wrap().
						Gap(8).
						AlignItems(ui.Center).
						Children(func() {
							browserDisabled := targetURL == ""
							browserBtn := renderFallbackPrimaryButton(c, pal, "external-link", "在浏览器中打开", browserDisabled)
							if !browserDisabled && browserBtn.Clicked() {
								openURL(targetURL)
							}

							appDisabled := localPath == "" || runtime.GOOS == "js"
							appBtn := renderFallbackSecondaryButton(c, pal, "folder-open", "用系统默认应用打开", appDisabled)
							if !appDisabled && appBtn.Clicked() {
								openPath(localPath)
							}

							if opts.OnRetry != nil {
								retryBtn := renderFallbackSecondaryButton(c, pal, "refresh", "重试内嵌加载", false)
								if retryBtn.Clicked() {
									opts.OnRetry()
								}
							}
						})
				})
		})
}

func renderFallbackPrimaryButton(c *ui.Context, pal theme.Palette, iconName, label string, disabled bool) ui.Element {
	bg := pal.SubmitBg
	fg := pal.SubmitInk
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
	}
	el := ui.Row(c).
		Key("bridge-btn-"+label).
		Height(34).
		Padding(0, 14).
		Gap(6).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Label(label).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		el.Cursor(ui.CursorPointer)
		if el.Hovered() {
			el.Background(pal.Orange)
		}
	}
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(c, svg).FontSize(14).TextColor(fg)
		}
		ui.Text(c, label).FontSize(12.5).Bold().TextColor(fg).NoWrap()
	})
	return el
}

func renderFallbackSecondaryButton(c *ui.Context, pal theme.Palette, iconName, label string, disabled bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Ink
	border := pal.Border
	if disabled {
		bg = pal.WellBg
		fg = pal.Subtle
	}
	el := ui.Row(c).
		Key("bridge-btn-"+label).
		Height(34).
		Padding(0, 12).
		Gap(6).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, border).
		Label(label).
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
			ui.Icon(c, svg).FontSize(14).TextColor(fg)
		}
		ui.Text(c, label).FontSize(12.5).TextColor(fg).NoWrap()
	})
	return el
}
