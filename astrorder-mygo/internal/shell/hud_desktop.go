//go:build !js

package shell

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// hudPlatform manages an optional native desktop Spotlight Panel window
// (Panel: true, Frameless, Transparent, VibrancyHUD) invoked by global hotkeys.
type hudPlatform struct {
	state *hudState

	mu       sync.Mutex
	win      *mygo.Window
	quitting bool
}

func newHUDPlatform(state *hudState) *hudPlatform {
	return &hudPlatform{state: state}
}

func (p *hudPlatform) supported() bool {
	return p != nil && mygo.App.IsReady()
}

func (p *hudPlatform) isVisible() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	win := p.win
	p.mu.Unlock()
	return win != nil && win.IsVisible()
}

func (p *hudPlatform) show() {
	if !p.supported() {
		return
	}
	mygo.RunOnMain(func() {
		p.mu.Lock()
		win := p.win
		p.mu.Unlock()

		if win == nil {
			win = mygo.NewWindow(mygo.WindowOptions{
				Title:           "星序 · 快捷指挥",
				Panel:           true,
				Hidden:          true,
				Frameless:       true,
				Transparent:     true,
				Vibrancy:        mygo.VibrancyHUD,
				CornerRadius:    14,
				Width:           hudPanelWidth,
				Height:          hudPanelHeight,
				DisableResize:   true,
				BackgroundColor: "transparent",
				Content:         ui.View(p.state.ViewWindow),
			})
			win.SetAlwaysOnTop(true)
			win.SetSkipTaskbar(true)
			win.OnClose(func(e *mygo.CloseEvent) {
				p.mu.Lock()
				q := p.quitting
				p.mu.Unlock()
				if !q {
					e.PreventDefault()
					win.Hide()
				}
			})
			win.OnBlur(win.Hide)
			win.OnClosed(func() {
				p.mu.Lock()
				p.win = nil
				p.mu.Unlock()
			})
			p.mu.Lock()
			p.win = win
			p.mu.Unlock()
		}

		d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
		if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
			x := d.WorkArea.X + (d.WorkArea.Width-hudPanelWidth)/2
			y := d.WorkArea.Y + (d.WorkArea.Height-hudPanelHeight)/4
			win.SetPosition(x, y)
		}
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
		win.Invalidate()
	})
}

func (p *hudPlatform) hide() {
	if p == nil {
		return
	}
	p.mu.Lock()
	win := p.win
	p.mu.Unlock()
	if win != nil {
		win.Hide()
	}
}

func (p *hudPlatform) invalidate() {
	if p == nil {
		return
	}
	p.mu.Lock()
	win := p.win
	p.mu.Unlock()
	if win != nil {
		win.Invalidate()
	}
}

func (p *hudPlatform) destroy() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.quitting = true
	win := p.win
	p.win = nil
	p.mu.Unlock()
	if win != nil {
		win.Destroy()
	}
}
