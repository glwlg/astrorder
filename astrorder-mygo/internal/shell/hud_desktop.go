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

func clampHUDPosition(workArea mygo.Rectangle, panelW, panelH int) (int, int, bool) {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return 0, 0, false
	}
	x := workArea.X + (workArea.Width-panelW)/2
	y := workArea.Y + (workArea.Height-panelH)/4
	const margin = 12
	minX := workArea.X + margin
	maxX := workArea.X + workArea.Width - panelW - margin
	if maxX < minX {
		minX = workArea.X
		maxX = workArea.X
	}
	minY := workArea.Y + margin
	maxY := workArea.Y + workArea.Height - panelH - margin
	if maxY < minY {
		minY = workArea.Y
		maxY = workArea.Y
	}
	if x < minX {
		x = minX
	} else if x > maxX {
		x = maxX
	}
	if y < minY {
		y = minY
	} else if y > maxY {
		y = maxY
	}
	return x, y, true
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
		if x, y, ok := clampHUDPosition(d.WorkArea, hudPanelWidth, hudPanelHeight); ok {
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

func (p *hudPlatform) reclamp() {
	if !p.supported() {
		return
	}
	mygo.RunOnMain(func() {
		p.mu.Lock()
		win := p.win
		p.mu.Unlock()
		if win == nil || win.IsDestroyed() || !win.IsVisible() {
			return
		}
		curX, curY := win.Position()
		d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: curX, Y: curY})
		if d.WorkArea.Width <= 0 || d.WorkArea.Height <= 0 {
			d = mygo.Screen.PrimaryDisplay()
		}
		if x, y, ok := clampHUDPosition(d.WorkArea, hudPanelWidth, hudPanelHeight); ok {
			win.SetPosition(x, y)
		}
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
