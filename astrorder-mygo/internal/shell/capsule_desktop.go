//go:build !js

package shell

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// capsulePlatform hosts the Floating Recording Capsule in a secondary frameless,
// transparent, always-on-top, SkipTaskbar, VibrancyGlassClear native desktop window.
type capsulePlatform struct {
	state *capsuleState

	mu       sync.Mutex
	win      *mygo.Window
	quitting bool
}

func newCapsulePlatform(state *capsuleState) *capsulePlatform {
	return &capsulePlatform{state: state}
}

func (p *capsulePlatform) show() bool {
	if p == nil || !mygo.App.IsReady() {
		return false
	}

	p.mu.Lock()
	win := p.win
	p.mu.Unlock()

	if win == nil {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "星序录音胶囊",
			Width:           capsuleWindowWidth,
			Height:          capsuleWindowHeight,
			Frameless:       true,
			Transparent:     true,
			AlwaysOnTop:     true,
			SkipTaskbar:     true,
			DisableResize:   true,
			DisableMinimize: true,
			DisableMaximize: true,
			CornerRadius:    32,
			Vibrancy:        mygo.VibrancyGlassClear,
			BackgroundColor: "transparent",
			Hidden:          true,
			Content:         ui.View(p.state.ViewWindow),
		})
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
			p.win = nil
			p.mu.Unlock()
		})
		p.mu.Lock()
		p.win = win
		p.mu.Unlock()
	}

	// Position neatly at bottom-center above the taskbar on the active display.
	d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
		x := d.WorkArea.X + (d.WorkArea.Width-capsuleWindowWidth)/2
		y := d.WorkArea.Y + d.WorkArea.Height - capsuleWindowHeight - 28
		win.SetPosition(x, y)
	}
	win.ShowInactive()
	win.Invalidate()
	return true
}

func (p *capsulePlatform) hide() {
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

func (p *capsulePlatform) invalidate() {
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

func (p *capsulePlatform) destroy() {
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
