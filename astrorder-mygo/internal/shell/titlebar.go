package shell

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

// BraunTitleBarHeight matches Wails DesktopTitleBar (--astr-desktop-titlebar-height: 34px).
const BraunTitleBarHeight float32 = 34

var (
	tbChassisBg = s.LightDark(s.Hex("#EAE8E1"), s.Hex("#17181C"))
	tbKeyFace   = s.LightDark(s.Hex("#F7F6F2"), s.Hex("#25272E"))
	tbKeyBorder = s.LightDark(s.Hex("#D4D1C7"), s.Hex("#363942"))
	tbSepCol    = s.LightDark(s.Hex("#CFCBC0"), s.Hex("#333640"))
)

type titleBarActions struct {
	KeyPrefix      string
	Tag            string
	ShowControls   bool
	IsMaximized    func() bool
	OnMinimize     func()
	OnToggleMax    func()
	OnClose        func()
	OnRefreshClick func()
}

// renderBraunTitleBar draws the 1:1 Braun ET66 custom desktop window titlebar
// matching frontend/src/components/DesktopTitleBar.tsx and brightWorkbench.css:
//   - 34px warm chassis strip with native .DragWindow() drag & double-click maximize
//   - Left: 16×16 Astrorder logo + "星序" + hairline separator + monospace tag ("ASTRORDER" / "SETTINGS · 设置")
//   - Right (Windows/Linux): 32×22 Braun keycap Minimize, Maximize/Restore (with .MaximizeButton() for Win11 Snap Layouts), and Braun Orange Close
func renderBraunTitleBar(darkSig *ui.Signal[bool], act titleBarActions) {
	c := ui.Current()
	if c == nil {
		return
	}
	bar := c.TitleBar()
	sizeReader := c.Size()

	prefix := act.KeyPrefix
	if prefix == "" {
		prefix = "tb"
	}

	initialMax := false
	if act.IsMaximized != nil {
		initialMax = act.IsMaximized()
	}
	maxSig := ui.NewSignal(initialMax)
	if act.IsMaximized != nil {
		ui.Watch(func() ui.Size {
			return sizeReader.Get()
		}, func(_, _ ui.Size) {
			maxSig.Set(act.IsMaximized())
		})
	}

	toggleMax := func() {
		if act.OnToggleMax != nil {
			act.OnToggleMax()
		}
		if act.IsMaximized != nil {
			maxSig.Set(act.IsMaximized())
		}
	}

	ui.Row().Key(prefix+"-bar").
		Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				b := bar.Get()
				h := BraunTitleBarHeight
				if b.Height > h {
					h = b.Height
				}
				return s.Height(h)
			}),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Background(tbChassisBg),
			s.BorderColor(theme.ColorBorder),
			s.BorderWidth(0, 0, 1, 0),
		).
		Children(func() {
			// Full-bleed draggable brand region (double-click toggles maximize natively via DragWindow).
			drag := ui.Row().Key(prefix+"-drag").
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Height(s.Fill),
					s.Dynamic(func() s.Attr {
						b := bar.Get()
						leftPad := float32(14)
						if runtime.GOOS == "darwin" {
							if b.Left > 0 {
								leftPad = b.Left + 10
							} else {
								leftPad = 78
							}
						}
						return s.Padding(0, 12, 0, leftPad)
					}),
					s.Align(s.Center),
				).
				DragWindow()
			if act.OnToggleMax != nil {
				drag.OnWindowDoubleClick(toggleMax)
			}
			drag.Children(func() {
				ui.Row().Key(prefix+"-brand").
					Style(s.Gap(7), s.Align(s.Center)).
					PassThrough(true).
					Children(func() {
						ui.Image(func() ui.ImageSource {
							dark := false
							if darkSig != nil {
								dark = darkSig.Get()
							}
							if bmp := theme.BrandLogo(dark); bmp != nil {
								return bmp
							}
							return nil
						}).Fit(ui.Contain).Style(s.Width(16), s.Height(16), s.NoShrink(true))

						ui.Text("星序").
							Style(s.FontSize(12), s.FontWeight(650), s.TextColor(theme.ColorInk), s.SingleLine(true))
						ui.Box().
							Style(s.Width(1), s.Height(10), s.Background(tbSepCol), s.NoShrink(true))
						if act.Tag != "" {
							ui.Text(act.Tag).
								Style(s.Font("monospace"), s.FontSize(9.5), s.FontWeight(600), s.TextColor(theme.ColorMuted), s.SingleLine(true), s.Ellipsis("…"))
						}
					})
			})

			// Right-side custom Braun keycap window controls on Windows/Linux (macOS keeps native traffic lights).
			if act.ShowControls && runtime.GOOS != "darwin" {
				ui.Row().Key(prefix+"-controls").
					Style(s.Height(s.Fill), s.Padding(0, 10, 0, 0), s.Gap(4), s.Align(s.Center), s.NoShrink(true)).
					Children(func() {
						renderTitleBarControlBtn(prefix+"-min", func() string { return "最小化" }, false, false, darkSig, nil, func(p *ui.Painter, r ui.Rect, col s.Color, _ bool) {
							y := r.Y + r.H*0.56
							p.Fill(ui.Rect{X: r.X + 2, Y: y, W: r.W - 4, H: 1.4}, col, 0.7)
						}, act.OnMinimize)

						renderTitleBarControlBtn(prefix+"-max", func() string {
							if maxSig.Get() {
								return "还原窗口"
							}
							return "最大化"
						}, true, false, darkSig, maxSig, func(p *ui.Painter, r ui.Rect, col s.Color, dark bool) {
							if maxSig.Peek() {
								chassisFill := s.Hex("#EAE8E1")
								if dark {
									chassisFill = s.Hex("#17181C")
								}
								// Dual overlapping restore squares
								back := ui.Rect{X: r.X + 3.5, Y: r.Y + 1.5, W: 6.5, H: 6.5}
								p.Border(back, col, 1.2, 1.15)
								front := ui.Rect{X: r.X + 1.5, Y: r.Y + 3.5, W: 6.5, H: 6.5}
								p.Fill(front, chassisFill, 1.0)
								p.Border(front, col, 1.2, 1.2)
							} else {
								box := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}
								p.Border(box, col, 1.3, 1.25)
							}
						}, toggleMax)

						renderTitleBarControlBtn(prefix+"-close", func() string { return "关闭" }, false, true, darkSig, nil, func(p *ui.Painter, r ui.Rect, col s.Color, _ bool) {
							var path ui.Path
							path.MoveTo(r.X+2.4, r.Y+2.4)
							path.LineTo(r.X+r.W-2.4, r.Y+r.H-2.4)
							path.MoveTo(r.X+r.W-2.4, r.Y+2.4)
							path.LineTo(r.X+2.4, r.Y+r.H-2.4)
							p.StrokePath(&path, 1.35, col)
						}, act.OnClose)
					})
			}
		})
}

func renderTitleBarControlBtn(
	key string,
	labelFn func() string,
	isMaximize, isClose bool,
	darkSig *ui.Signal[bool],
	maxSig *ui.Signal[bool],
	drawGlyph func(p *ui.Painter, r ui.Rect, col s.Color, dark bool),
	onClick func(),
) {
	hovered := ui.NewSignal(false)
	var glyphEl ui.Element

	hoverAttr := s.Hover(
		s.Background(tbKeyFace),
		s.BorderWidth(1, 1, 1.5, 1),
		s.BorderColor(tbKeyBorder),
	)
	if isClose {
		hoverAttr = s.Hover(
			s.Background(s.Hex("#DC5A24")),
			s.BorderWidth(1, 1, 1, 1),
			s.BorderColor(s.Hex("#A73E12")),
		)
	}

	btn := ui.ButtonBase().Key(key).
		Style(
			s.Width(32),
			s.Height(22),
			s.Radius(6),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			hoverAttr,
		).
		Tooltip(labelFn).
		Label(labelFn).
		OnHover(func(in bool) {
			hovered.Set(in)
		}).
		OnClick(func() {
			if onClick != nil {
				onClick()
			}
		})

	if isMaximize {
		btn.MaximizeButton()
	}

	btn.Children(func() {
		ui.Box().Ref(&glyphEl).Style(s.Width(12), s.Height(12)).Draw(func(painter *ui.Painter, r ui.Rect) {
			if drawGlyph == nil {
				return
			}
			dark := false
			if darkSig != nil {
				dark = darkSig.Peek()
			}
			pal := theme.For(dark)
			glyphCol := pal.Muted
			if hovered.Peek() {
				if isClose {
					glyphCol = s.Hex("#FFFFFF")
				} else {
					glyphCol = pal.Ink
				}
			}
			drawGlyph(painter, r, glyphCol, dark)
		})
	})

	ui.Effect(func() {
		_ = hovered.Get()
		if darkSig != nil {
			_ = darkSig.Get()
		}
		if maxSig != nil {
			_ = maxSig.Get()
		}
		if glyphEl.Valid() {
			glyphEl.Repaint()
		}
	})
}
