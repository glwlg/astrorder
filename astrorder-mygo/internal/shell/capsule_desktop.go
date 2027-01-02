//go:build !js

package shell

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// capsulePlatform hosts the Floating Recording Capsule in a secondary frameless,
// transparent, always-on-top, SkipTaskbar, Panel native desktop window.
//
// On Windows, setting Panel: true + Frameless: true + Transparent: true +
// DisableResize: true + DisableShadow: true + CornerRadius: 0 (without system
// Vibrancy) activates MyGo's drawsAll WS_POPUP + WS_EX_TOOLWINDOW + WS_EX_TOPMOST
// + WS_EX_NOREDIRECTIONBITMAP path so DirectComposition renders the crisp rounded
// Braun glass pill + soft shadow with true per-pixel transparency and zero
// rectangular DWM border or acrylic box artifacts.
type capsulePlatform struct {
	state *capsuleState

	mu         sync.Mutex
	win        *mygo.Window
	positioned bool
	quitting   bool
}

func newCapsulePlatform(state *capsuleState) *capsulePlatform {
	return &capsulePlatform{state: state}
}

func defaultCapsulePosition(w, h int, workArea mygo.Rectangle) (int, int) {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return 80, 48
	}
	x := workArea.X + (workArea.Width-w)/2
	y := workArea.Y + workArea.Height - h - 24
	if x < workArea.X+12 {
		x = workArea.X + 12
	}
	if y < workArea.Y+12 {
		y = workArea.Y + 12
	}
	return x, y
}

func clampCapsulePosition(x, y, w, h int, workArea mygo.Rectangle, margin int) (int, int, bool) {
	if workArea.Width <= 0 || workArea.Height <= 0 {
		return x, y, false
	}
	minX := workArea.X + margin
	maxX := workArea.X + workArea.Width - w - margin
	if maxX < minX {
		minX = workArea.X
		maxX = workArea.X
	}
	minY := workArea.Y + margin
	maxY := workArea.Y + workArea.Height - h - margin
	if maxY < minY {
		minY = workArea.Y
		maxY = workArea.Y
	}
	nx := x
	ny := y
	if nx < minX {
		nx = minX
	} else if nx > maxX {
		nx = maxX
	}
	if ny < minY {
		ny = minY
	} else if ny > maxY {
		ny = maxY
	}
	return nx, ny, nx != x || ny != y
}

func resolveCapsuleWorkArea() mygo.Rectangle {
	d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
		return d.WorkArea
	}
	pd := mygo.Screen.PrimaryDisplay()
	if pd.WorkArea.Width > 0 && pd.WorkArea.Height > 0 {
		return pd.WorkArea
	}
	return pd.Bounds
}

func (p *capsulePlatform) show() bool {
	if p == nil || !mygo.App.IsReady() {
		return false
	}

	p.mu.Lock()
	if p.quitting {
		p.mu.Unlock()
		return false
	}
	p.mu.Unlock()

	shown := false
	mygo.RunOnMain(func() {
		p.mu.Lock()
		if p.quitting {
			p.mu.Unlock()
			return
		}
		win := p.win
		if win != nil && win.IsDestroyed() {
			p.win = nil
			p.positioned = false
			win = nil
		}
		p.mu.Unlock()

		if win == nil {
			win = mygo.NewWindow(mygo.WindowOptions{
				Title:           "星序录音胶囊",
				Width:           capsuleWindowWidth,
				Height:          capsuleWindowHeight,
				Panel:           true,
				Frameless:       true,
				Transparent:     true,
				AlwaysOnTop:     true,
				SkipTaskbar:     true,
				DisableResize:   true,
				DisableMinimize: true,
				DisableMaximize: true,
				DisableShadow:   true,
				CornerRadius:    0,
				BackgroundColor: "transparent",
				Hidden:          true,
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
					p.state.Hide()
				}
			})
			win.OnClosed(func() {
				p.mu.Lock()
				if p.win == win {
					p.win = nil
					p.positioned = false
				}
				p.mu.Unlock()
			})
			p.mu.Lock()
			if p.quitting {
				p.mu.Unlock()
				win.Destroy()
				return
			}
			p.win = win
			p.mu.Unlock()
		}

		workArea := resolveCapsuleWorkArea()
		p.mu.Lock()
		alreadyPositioned := p.positioned
		if !alreadyPositioned {
			p.positioned = true
		}
		p.mu.Unlock()

		if !alreadyPositioned {
			x, y := defaultCapsulePosition(capsuleWindowWidth, capsuleWindowHeight, workArea)
			win.SetPosition(x, y)
		} else {
			curX, curY := win.Position()
			if nx, ny, changed := clampCapsulePosition(curX, curY, capsuleWindowWidth, capsuleWindowHeight, workArea, 12); changed {
				win.SetPosition(nx, ny)
			}
		}
		if win.IsMinimized() {
			win.Restore()
		}
		win.SetAlwaysOnTop(true)
		win.ShowInactive()
		win.Invalidate()
		shown = true
	})
	return shown
}

func (p *capsulePlatform) hide() {
	if p == nil {
		return
	}
	p.mu.Lock()
	win := p.win
	p.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(func() {
			if !win.IsDestroyed() {
				win.Hide()
			}
		})
		return
	}
	win.Hide()
}

func (p *capsulePlatform) invalidate() {
	if p == nil {
		return
	}
	p.mu.Lock()
	win := p.win
	p.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Invalidate()
	}
}

func (p *capsulePlatform) reclamp() {
	if p == nil || !mygo.App.IsReady() {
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
		workArea := d.WorkArea
		if workArea.Width <= 0 || workArea.Height <= 0 {
			workArea = resolveCapsuleWorkArea()
		}
		if nx, ny, changed := clampCapsulePosition(curX, curY, capsuleWindowWidth, capsuleWindowHeight, workArea, 12); changed {
			win.SetPosition(nx, ny)
		}
	})
}

func (p *capsulePlatform) destroy() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.quitting = true
	win := p.win
	p.win = nil
	p.positioned = false
	p.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		if mygo.App.IsReady() {
			mygo.RunOnMain(func() {
				if !win.IsDestroyed() {
					win.Destroy()
				}
			})
			return
		}
		win.Destroy()
	}
}
