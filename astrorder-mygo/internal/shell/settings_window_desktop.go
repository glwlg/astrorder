//go:build !js

package shell

import (
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

		win.OnClosed(func() {
			m.releaseEmbeddedWebView()
			m.mu.Lock()
			if m.win == win {
				m.win = nil
				m.webHost = nil
				m.pluginHost = nil
			}
			m.mu.Unlock()
			if m.wb != nil && m.wb.settingsPage != nil {
				m.wb.settingsPage.SetStandalonePluginHost(nil)
			}
		})

		m.mu.Lock()
		if m.quitting {
			m.mu.Unlock()
			pluginHost.Release()
			win.Destroy()
			return false
		}
		m.win = win
		m.webHost = webHost
		m.pluginHost = pluginHost
		m.mu.Unlock()
		if m.wb != nil && m.wb.settingsPage != nil {
			m.wb.settingsPage.SetStandalonePluginHost(pluginHost)
		}
	}

	if win.IsMinimized() {
		win.Restore()
	}
	win.Show()
	win.Focus()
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

// Invalidate is kept as a lightweight no-op compatibility hook in MyGo 1.0;
// reactive updates flow through Store.BindUIContext and LocalRev automatically.
func (m *settingsWindowManager) Invalidate() {}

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
	m.mu.Unlock()
	if m.wb != nil && m.wb.settingsPage != nil {
		m.wb.settingsPage.SetStandalonePluginHost(nil)
	}
	if win != nil && !win.IsDestroyed() {
		win.Destroy()
	}
}

func (m *settingsWindowManager) viewWindow() {
	c := ui.Current()
	if m == nil || m.wb == nil || c == nil {
		return
	}
	m.wb.store.BindUIContext(c)
	theme.BindWindowTheme(c, m.wb.store.DarkSig())

	m.syncTabHistory()

	registerNavShortcuts(
		func() { m.stepTabHistory(-1) },
		func() { m.stepTabHistory(1) },
	)

	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		if !c.ShortcutRepeated() {
			m.Hide()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyR, func() {
		if c.ShortcutRepeated() {
			return
		}
		if m.wb.settingsPage != nil {
			m.wb.settingsPage.Refresh()
		}
		m.wb.store.PushWindowToast(state.ToastWindowSettings, "已刷新设置页", state.ToastInfo, 2*time.Second)
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyD, func() {
		if !c.ShortcutRepeated() {
			m.wb.ToggleTheme()
		}
	})

	m.mu.Lock()
	win := m.win
	m.mu.Unlock()

	ui.Column().Key("settings-standalone-root").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.ColorCanvasBg)).
		Draw(func(_ *ui.Painter, _ ui.Rect) {
			m.syncTabHistory()
		}).
		Children(func() {
			renderBraunTitleBar(m.wb.store.DarkSig(), titleBarActions{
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
			ui.Box().Key("settings-standalone-body").
				Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
				Children(func() {
					m.wb.settingsPage.ViewStandalone(m.Hide)
				})
		})

	m.wb.renderWindowToasts(state.ToastWindowSettings)
}
