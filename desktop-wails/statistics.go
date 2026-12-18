package main

import (
	"errors"
	"math"
	"net/url"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// StatisticsCutout describes an overlapping DOM overlay rectangle (in main
// window CSS pixels) punched out of the native child WebView window region so
// sidebar popovers, tooltips, Dynamic Island notices, and toast notifications
// remain visible and interactive without hiding the embedded page.
type StatisticsCutout struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Radius float64 `json:"radius,omitempty"`
}

// StatisticsBounds uses CSS pixels within the main window's client area.
type StatisticsBounds struct {
	X       float64            `json:"x"`
	Y       float64            `json:"y"`
	Width   float64            `json:"width"`
	Height  float64            `json:"height"`
	Scale   float64            `json:"scale"`
	Cutouts []StatisticsCutout `json:"cutouts,omitempty"`
}

const maxStatisticsCutouts = 64

func (b StatisticsBounds) validate() error {
	for _, v := range []float64{b.X, b.Y, b.Width, b.Height, b.Scale} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100000 {
			return errors.New("invalid statistics view bounds")
		}
	}
	if len(b.Cutouts) > maxStatisticsCutouts {
		return errors.New("too many embedded view cutouts")
	}
	for _, c := range b.Cutouts {
		for _, v := range []float64{c.X, c.Y, c.Width, c.Height, c.Radius} {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < -10000 || v > 100000 {
				return errors.New("invalid embedded view cutout")
			}
		}
		if c.Width < 0 || c.Height < 0 || c.Radius < 0 {
			return errors.New("invalid embedded view cutout")
		}
	}
	return nil
}
func validateStatisticsAddress(address string) error {
	u, err := url.Parse(address)
	if err != nil || strings.ContainsAny(address, "\r\n\x00") || u == nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("嵌入页面地址必须是完整的 http 或 https 地址，且不能包含用户名或密码")
	}
	return nil
}

func cloneStatisticsBounds(b StatisticsBounds) StatisticsBounds {
	out := b
	if len(b.Cutouts) > 0 {
		out.Cutouts = append([]StatisticsCutout(nil), b.Cutouts...)
	} else {
		out.Cutouts = nil
	}
	return out
}

func statisticsBoundsEqual(a, b StatisticsBounds) bool {
	if math.Round(a.X) != math.Round(b.X) ||
		math.Round(a.Y) != math.Round(b.Y) ||
		math.Round(a.Width) != math.Round(b.Width) ||
		math.Round(a.Height) != math.Round(b.Height) ||
		a.Scale != b.Scale ||
		len(a.Cutouts) != len(b.Cutouts) {
		return false
	}
	for i := range a.Cutouts {
		ca, cb := a.Cutouts[i], b.Cutouts[i]
		if math.Round(ca.X) != math.Round(cb.X) ||
			math.Round(ca.Y) != math.Round(cb.Y) ||
			math.Round(ca.Width) != math.Round(cb.Width) ||
			math.Round(ca.Height) != math.Round(cb.Height) ||
			math.Round(ca.Radius) != math.Round(cb.Radius) {
			return false
		}
	}
	return true
}

type StatisticsView struct {
	shell         *ShellService
	mu            sync.Mutex
	window        *application.WebviewWindow
	address       string
	visible       bool
	hasCutouts    bool
	lastBounds    StatisticsBounds
	hasLastBounds bool
}

func (s *StatisticsView) show(address string, bounds StatisticsBounds, refresh bool) error {
	if err := validateStatisticsAddress(address); err != nil {
		return err
	}
	if err := bounds.validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.window != nil && s.visible && !refresh && address == s.address && s.hasLastBounds && statisticsBoundsEqual(s.lastBounds, bounds) {
		return nil
	}
	if s.window == nil {
		// This is a top-level web document, not an HTML iframe. The native child
		// HWND provides the visual embedding without changing SameSite semantics.
		initW := max(int(math.Round(bounds.Width)), 320)
		initH := max(int(math.Round(bounds.Height)), 320)
		s.window = s.shell.app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name: "embedded-integration", Title: "集成页面", URL: address,
			Width: initW, Height: initH, Hidden: true, Frameless: true, DisableResize: true,
			BackgroundColour: application.NewRGB(248, 247, 243),
			Windows:          application.WindowsWindow{HiddenOnTaskbar: true, DisableFramelessWindowDecorations: true},
		})
		s.window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); go s.hide() })
	} else if refresh {
		if address != s.address {
			s.window.SetURL(address)
		} else {
			s.window.Reload()
		}
	} else if address != s.address {
		s.window.SetURL(address)
	}
	s.address = address
	if bounds.Width < 1 || bounds.Height < 1 {
		s.window.Hide()
		s.visible = false
		s.hasLastBounds = false
		return nil
	}
	var err error
	var hasCutouts bool
	application.InvokeSync(func() { hasCutouts, err = placeStatisticsWindow(s.window, s.shell.window, bounds, s.hasCutouts) })
	if err != nil {
		s.window.Hide()
		s.visible = false
		s.hasLastBounds = false
		return err
	}
	s.hasCutouts = hasCutouts
	s.lastBounds = cloneStatisticsBounds(bounds)
	s.hasLastBounds = true
	if !s.visible {
		s.window.Show()
		s.visible = true
	}
	return nil
}
func (s *StatisticsView) hide() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.window != nil {
		s.window.Hide()
		s.visible = false
		s.hasLastBounds = false
	}
}

func (s *StatisticsView) invalidateBounds() {
	s.mu.Lock()
	s.hasLastBounds = false
	win := s.window
	visible := s.visible
	s.mu.Unlock()
	if visible && win != nil {
		nudgeWebView2Bounds(win)
	}
}
