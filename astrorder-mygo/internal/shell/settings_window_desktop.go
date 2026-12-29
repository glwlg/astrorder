//go:build !js

package shell

import (
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
	"astrorder.dev/mygo/resources/icons"
)

// SettingsWindowTitle is the native window title for the standalone Settings window.
const SettingsWindowTitle = "星序 · 设置"

// settingsWindowManager hosts the 13-Tab Settings Workbench inside a dedicated
// standalone native desktop mygo.Window on Desktop (!js), falling back cleanly
// to in-window RouteSettings during headless ui.NewTester runs (!mygo.App.IsReady()).
type settingsWindowManager struct {
	wb *Workbench

	mu          sync.Mutex
	win         *mygo.Window
	webHost     *bridge.WebHost
	pluginHost  *plugins_host.Host
	unsub       func()
	quitting    bool
	tabHist     historyStack[string]
	tabApplying bool
}

func newSettingsWindowManager(wb *Workbench) *settingsWindowManager {
	return &settingsWindowManager{
		wb:      wb,
		tabHist: newHistoryStack[string](50),
	}
}

func (m *settingsWindowManager) syncTabHistory() {
	if m == nil || m.wb == nil || m.wb.settingsPage == nil {
		return
	}
	tab := m.wb.settingsPage.ActiveTab()
	if tab == "" {
		return
	}
	m.mu.Lock()
	if !m.tabApplying {
		m.tabHist.Record(tab, nil)
	}
	m.mu.Unlock()
}

func (m *settingsWindowManager) stepTabHistory(delta int) bool {
	if m == nil || m.wb == nil || m.wb.settingsPage == nil || delta == 0 {
		return false
	}
	m.syncTabHistory()
	m.mu.Lock()
	if m.tabApplying {
		m.mu.Unlock()
		return false
	}
	var target string
	var ok bool
	if delta < 0 {
		target, ok = m.tabHist.Back()
	} else {
		target, ok = m.tabHist.Forward()
	}
	if !ok {
		m.mu.Unlock()
		return false
	}
	m.tabApplying = true
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.tabApplying = false
		m.mu.Unlock()
	}()

	m.wb.settingsPage.SetTab(target)
	m.Invalidate()
	return true
}

// Open opens (or focuses & updates) the standalone native Settings window.
// Returns false when mygo.App is not ready (e.g., headless tests), signaling
// Workbench to fall back to in-window RouteSettings.
func (m *settingsWindowManager) Open(tab string) bool {
	if m == nil || m.wb == nil || !mygo.App.IsReady() {
		return false
	}

	if m.wb.settingsPage != nil {
		m.wb.settingsPage.SetTab(tab)
		m.syncTabHistory()
	}

	m.mu.Lock()
	if m.quitting {
		m.mu.Unlock()
		return false
	}
	win := m.win
	m.mu.Unlock()

	if win == nil {
		tbStyle := mygo.TitleBarHidden
		hideBtns := runtime.GOOS != "darwin"
		if runtime.GOOS == "darwin" {
			tbStyle = mygo.TitleBarHiddenInset
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:             SettingsWindowTitle,
			Width:             1140,
			Height:            760,
			MinWidth:          860,
			MinHeight:         580,
			TitleBarStyle:     tbStyle,
			TitleBarHeight:    int(BraunTitleBarHeight),
			HideWindowButtons: hideBtns,
			BackgroundColor:   "light-dark(#FBFAF7, #1B1C20)",
			StateKey:          "astrorder-mygo-settings",
			Content:           ui.View(m.viewWindow),
		})
		if iconBytes, err := icons.FS.ReadFile("raster/brand-logo.png"); err == nil && len(iconBytes) > 0 {
			_ = win.SetIcon(iconBytes)
		}

		webHost := bridge.NewWebHost()
		webHost.SetWindow(win)
		pluginHost := plugins_host.New(webHost, m.wb.client, m.wb.store)

		win.OnClose(func(e *mygo.CloseEvent) {
			m.releaseEmbeddedWebView()
			m.mu.Lock()
			q := m.quitting
			m.mu.Unlock()
			if !q {
				e.PreventDefault()
				win.Hide()
			}
		})

		unsub := m.wb.store.Subscribe(func() {
			m.Invalidate()
		})

		win.OnClosed(func() {
			m.releaseEmbeddedWebView()
			m.mu.Lock()
			var drop func()
			if m.win == win {
				m.win = nil
				m.webHost = nil
				m.pluginHost = nil
				drop = m.unsub
				m.unsub = nil
			}
			m.mu.Unlock()
			if m.wb != nil && m.wb.settingsPage != nil {
				m.wb.settingsPage.SetStandalonePluginHost(nil)
			}
			if drop != nil {
				drop()
			}
		})

		m.mu.Lock()
		if m.quitting {
			m.mu.Unlock()
			pluginHost.Release()
			unsub()
			win.Destroy()
			return false
		}
		m.win = win
		m.webHost = webHost
		m.pluginHost = pluginHost
		m.unsub = unsub
		m.mu.Unlock()
		if m.wb != nil && m.wb.settingsPage != nil {
			m.wb.settingsPage.SetStandalonePluginHost(pluginHost)
		}
	}

	win.Show()
	win.Focus()
	win.Invalidate()
	return true
}

// IsOpen reports whether the standalone Settings window is currently created and visible.
func (m *settingsWindowManager) IsOpen() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	win := m.win
	m.mu.Unlock()
	return win != nil && !win.IsDestroyed() && win.IsVisible()
}

func (m *settingsWindowManager) releaseEmbeddedWebView() {
	if m == nil {
		return
	}
	if m.wb != nil && m.wb.settingsPage != nil {
		m.wb.settingsPage.ReleaseRedactionWebView()
	}
	m.mu.Lock()
	ph := m.pluginHost
	wh := m.webHost
	m.mu.Unlock()
	if ph != nil {
		ph.Release()
	} else if wh != nil {
		wh.Release()
	}
}

// Hide hides the standalone Settings window without destroying it (instant re-open),
// releasing any active embedded WebView2 immediately so idle Settings uses 0 MB WebView RAM.
func (m *settingsWindowManager) Hide() {
	if m == nil {
		return
	}
	m.releaseEmbeddedWebView()
	m.mu.Lock()
	win := m.win
	m.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Hide()
	}
}

// Invalidate triggers a repaint on the standalone Settings window if visible.
func (m *settingsWindowManager) Invalidate() {
	if m == nil {
		return
	}
	m.mu.Lock()
	win := m.win
	m.mu.Unlock()
	if win != nil && !win.IsDestroyed() && win.IsVisible() {
		win.Invalidate()
	}
}

// Close destroys the standalone Settings window cleanly on app shutdown.
func (m *settingsWindowManager) Close() {
	if m == nil {
		return
	}
	m.releaseEmbeddedWebView()
	m.mu.Lock()
	m.quitting = true
	win := m.win
	m.win = nil
	m.webHost = nil
	m.pluginHost = nil
	unsub := m.unsub
	m.unsub = nil
	m.mu.Unlock()
	if m.wb != nil && m.wb.settingsPage != nil {
		m.wb.settingsPage.SetStandalonePluginHost(nil)
	}

	if unsub != nil {
		unsub()
	}
	if win != nil && !win.IsDestroyed() {
		win.Destroy()
	}
}

func (m *settingsWindowManager) viewWindow(c *ui.Context) {
	if m == nil || m.wb == nil || c == nil {
		return
	}
	var dark bool
	var hasSettingsToasts bool
	m.wb.store.Read(func(st *state.State) {
		dark = st.Dark
		hasSettingsToasts = len(state.FilterToastsForWindow(st.Toasts, state.ToastWindowSettings)) > 0
	})
	pal := theme.For(dark)
	c.SetTheme(theme.UITheme(dark))

	m.syncTabHistory()

	if navBack, navForward := navShortcutTriggered(c); navBack {
		m.stepTabHistory(-1)
	} else if navForward {
		m.stepTabHistory(1)
	}

	if c.Shortcut(ui.Cmd, ui.KeyW) && !c.ShortcutRepeated() {
		m.Hide()
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyR) && !c.ShortcutRepeated() {
		if m.wb.settingsPage != nil {
			m.wb.settingsPage.Refresh()
		}
		m.wb.store.PushWindowToast(state.ToastWindowSettings, "已刷新设置页", state.ToastInfo, 2*time.Second)
		m.Invalidate()
	}
	if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyD) && !c.ShortcutRepeated() {
		m.wb.ToggleTheme()
	}

	m.mu.Lock()
	win := m.win
	m.mu.Unlock()

	ui.Column(c.Key("settings-standalone-root")).
		Fill().
		Background(pal.CanvasBg).
		Children(func() {
			renderBraunTitleBar(c, pal, titleBarActions{
				KeyPrefix:    "settings-tb",
				Tag:          "SETTINGS · 设置",
				ShowControls: win != nil,
				IsMaximized: func() bool {
					return win != nil && win.IsMaximized()
				},
				OnMinimize: func() {
					if win != nil {
						win.Minimize()
					}
				},
				OnToggleMax: func() {
					if win == nil {
						return
					}
					if win.IsMaximized() {
						win.Unmaximize()
					} else {
						win.Maximize()
					}
				},
				OnClose: m.Hide,
			})
			ui.Box(c.Key("settings-standalone-body")).
				Grow(1).
				MinHeight(0).
				FillWidth().
				Children(func() {
					m.wb.settingsPage.ViewStandalone(c, m.Hide)
				})
		})

	if hasSettingsToasts {
		m.wb.renderWindowToasts(c, pal, state.ToastWindowSettings)
	}
}
