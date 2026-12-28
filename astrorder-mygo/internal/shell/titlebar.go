package shell

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

// BraunTitleBarHeight matches Wails DesktopTitleBar (--astr-desktop-titlebar-height: 34px).
const BraunTitleBarHeight float32 = 34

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
func renderBraunTitleBar(c *ui.Context, pal theme.Palette, act titleBarActions) {
	if c == nil {
		return
	}
	bar := c.TitleBar()
	h := BraunTitleBarHeight
	if bar.Height > h {
		h = bar.Height
	}
	leftPad := float32(14)
	if runtime.GOOS == "darwin" {
		if bar.Left > 0 {
			leftPad = bar.Left + 10
		} else {
			leftPad = 78
		}
	}

	chassisBg := ui.Hex("#EAE8E1")
	keyFace := ui.Hex("#F7F6F2")
	keyBorder := ui.Hex("#D4D1C7")
	keyBottom := ui.Hex("#C2BEB2")
	sepCol := ui.Hex("#CFCBC0")
	if pal.Dark {
		chassisBg = ui.Hex("#17181C")
		keyFace = ui.Hex("#25272E")
		keyBorder = ui.Hex("#363942")
		keyBottom = ui.Hex("#2E313A")
		sepCol = ui.Hex("#333640")
	}

	prefix := act.KeyPrefix
	if prefix == "" {
		prefix = "tb"
	}

	maximized := false
	if act.IsMaximized != nil {
		maximized = act.IsMaximized()
	}

	ui.Row(c.Key(prefix+"-bar")).
		FillWidth().
		Height(h).
		Shrink(0).
		AlignItems(ui.Center).
		Background(chassisBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Children(func() {
			// Full-bleed draggable brand region (double-click toggles maximize natively via DragWindow).
			drag := ui.Row(c.Key(prefix+"-drag")).
				Grow(1).
				MinWidth(0).
				FillHeight().
				Padding(0, 12, 0, leftPad).
				AlignItems(ui.Center).
				DragWindow()
			drag.Children(func() {
				ui.Row(c.Key(prefix+"-brand")).
					Gap(7).
					AlignItems(ui.Center).
					PassThrough().
					Children(func() {
						if bmp := theme.BrandLogo(pal.Dark); bmp != nil {
							ui.Image(c, bmp).Size(16, 16).Fit(ui.Contain).Shrink(0)
						}
						ui.Text(c, "星序").
							FontSize(12).
							FontWeight(650).
							TextColor(pal.Ink).
							SingleLine()
						ui.Box(c).
							Size(1, 10).
							Background(sepCol).
							Shrink(0)
						if act.Tag != "" {
							ui.Text(c, act.Tag).
								Font("monospace").
								FontSize(9.5).
								FontWeight(600).
								TextColor(pal.Muted).
								SingleLine().
								Ellipsis("…")
						}
					})
			})
			if drag.WindowDoubleClicked() && act.OnToggleMax != nil {
				act.OnToggleMax()
			}

			// Right-side custom Braun keycap window controls on Windows/Linux (macOS keeps native traffic lights).
			if act.ShowControls && runtime.GOOS != "darwin" {
				ui.Row(c.Key(prefix+"-controls")).
					FillHeight().
					Padding(0, 10, 0, 0).
					Gap(4).
					AlignItems(ui.Center).
					Shrink(0).
					Children(func() {
						renderTitleBarControlBtn(c, prefix+"-min", "最小化", false, false, pal, keyFace, keyBorder, keyBottom, func(p *ui.Painter, r ui.Rect, col ui.Color) {
							y := r.Y + r.H*0.56
							p.Fill(ui.Rect{X: r.X + 2, Y: y, W: r.W - 4, H: 1.4}, col, 0.7)
						}, act.OnMinimize)

						maxLabel := "最大化"
						if maximized {
							maxLabel = "还原窗口"
						}
						renderTitleBarControlBtn(c, prefix+"-max", maxLabel, true, false, pal, keyFace, keyBorder, keyBottom, func(p *ui.Painter, r ui.Rect, col ui.Color) {
							if maximized {
								// Dual overlapping restore squares
								back := ui.Rect{X: r.X + 3.5, Y: r.Y + 1.5, W: 6.5, H: 6.5}
								p.Stroke(back, col, 1.15, 1.2)
								front := ui.Rect{X: r.X + 1.5, Y: r.Y + 3.5, W: 6.5, H: 6.5}
								p.Fill(front, chassisBg, 1.0)
								p.Stroke(front, col, 1.2, 1.2)
							} else {
								box := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}
								p.Stroke(box, col, 1.25, 1.3)
							}
						}, act.OnToggleMax)

						renderTitleBarControlBtn(c, prefix+"-close", "关闭", false, true, pal, keyFace, keyBorder, keyBottom, func(p *ui.Painter, r ui.Rect, col ui.Color) {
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
	c *ui.Context,
	key, label string,
	isMaximize, isClose bool,
	pal theme.Palette,
	keyFace, keyBorder, keyBottom ui.Color,
	drawGlyph func(p *ui.Painter, r ui.Rect, col ui.Color),
	onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(32, 22).
		Radius(6).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Tooltip(label).
		Label(label).
		Shrink(0)
	if isMaximize {
		btn.MaximizeButton()
	}

	hovered := btn.Hovered()
	glyphCol := pal.Muted
	if hovered {
		if isClose {
			btn.Background(ui.Hex("#DC5A24")).
				BorderWidth(1, 1, 1, 1).
				BorderColor(ui.Hex("#A73E12"))
			glyphCol = ui.Hex("#FFFFFF")
		} else {
			btn.Background(keyFace).
				BorderWidth(1, 1, 1.5, 1).
				BorderColor(keyBorder)
			_ = keyBottom
			glyphCol = pal.Ink
		}
	}

	btn.Children(func() {
		ui.Box(c).Size(12, 12).Draw(func(painter *ui.Painter, r ui.Rect) {
			if drawGlyph != nil {
				drawGlyph(painter, r, glyphCol)
			}
		})
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}
