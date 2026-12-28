package settings

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

type buttonTone uint8

const (
	btnSecondary buttonTone = iota
	btnPrimary
	btnAccent
	btnDanger
	btnSoft
)

type segOption struct {
	Value string
	Label string
}

// settingsTokens mirrors frontend/src/components/settings.css Braun ET66 tokens
// for warm archival paper, 236px hardware rail, recessed troughs, and beveled keycaps.
type settingsTokens struct {
	paperBg       ui.Color
	railBg        ui.Color
	railHover     ui.Color
	troughBg      ui.Color
	inputBg       ui.Color
	rim           ui.Color
	keyBg         ui.Color
	keyHover      ui.Color
	keyBorder     ui.Color
	keyBottom     ui.Color
	keyHighlight  ui.Color
	keyShadow     ui.Color
	wellShadow    ui.Color
	cardShadow    ui.Color
	obsidianBg    ui.Color
	obsidianHover ui.Color
	obsidianInk   ui.Color
	orangeBar     ui.Color
	okFg          ui.Color
	okBg          ui.Color
	okBorder      ui.Color
	warnFg        ui.Color
	warnBg        ui.Color
	warnBorder    ui.Color
	dangerFg      ui.Color
	dangerBg      ui.Color
	dangerBorder  ui.Color
}

func tokensFor(p theme.Palette) settingsTokens {
	if p.Dark {
		return settingsTokens{
			paperBg:       ui.Hex("#1B1C20"),
			railBg:        ui.Hex("#16171B"),
			railHover:     ui.Hex("#202228"),
			troughBg:      ui.Hex("#111216"),
			inputBg:       ui.Hex("#24262B"),
			rim:           ui.Hex("#2C2F37"),
			keyBg:         ui.Hex("#272A31"),
			keyHover:      ui.Hex("#30343D"),
			keyBorder:     ui.Hex("#3A3E48"),
			keyBottom:     ui.Hex("#121317"),
			keyHighlight:  ui.RGBA(255, 255, 255, 0.08),
			keyShadow:     ui.RGBA(0, 0, 0, 0.42),
			wellShadow:    ui.RGBA(0, 0, 0, 0.40),
			cardShadow:    ui.RGBA(0, 0, 0, 0.36),
			obsidianBg:    ui.Hex("#E8E5DC"),
			obsidianHover: ui.Hex("#F3F1EA"),
			obsidianInk:   ui.Hex("#17181C"),
			orangeBar:     ui.Hex("#EC753D"),
			okFg:          ui.Hex("#74B88C"),
			okBg:          ui.RGBA(116, 184, 140, 0.14),
			okBorder:      ui.RGBA(116, 184, 140, 0.34),
			warnFg:        ui.Hex("#E5B25D"),
			warnBg:        ui.RGBA(229, 178, 93, 0.14),
			warnBorder:    ui.RGBA(229, 178, 93, 0.34),
			dangerFg:      ui.Hex("#F07D4B"),
			dangerBg:      ui.RGBA(240, 125, 75, 0.15),
			dangerBorder:  ui.RGBA(240, 125, 75, 0.34),
		}
	}
	return settingsTokens{
		paperBg:       ui.Hex("#FBFAF7"),
		railBg:        ui.Hex("#ECEAE1"),
		railHover:     ui.Hex("#F6F4ED"),
		troughBg:      ui.Hex("#DEDCD2"),
		inputBg:       ui.Hex("#F0EFE9"),
		rim:           ui.Hex("#CBC8BC"),
		keyBg:         ui.Hex("#FCFBF8"),
		keyHover:      ui.Hex("#FFFFFF"),
		keyBorder:     ui.Hex("#CFCCC1"),
		keyBottom:     ui.Hex("#BAB6AA"),
		keyHighlight:  ui.RGBA(255, 255, 255, 0.88),
		keyShadow:     ui.RGBA(24, 23, 19, 0.09),
		wellShadow:    ui.RGBA(24, 23, 19, 0.08),
		cardShadow:    ui.RGBA(24, 23, 19, 0.07),
		obsidianBg:    ui.Hex("#24262B"),
		obsidianHover: ui.Hex("#30333A"),
		obsidianInk:   ui.Hex("#FBFAF7"),
		orangeBar:     ui.Hex("#DC6028"),
		okFg:          ui.Hex("#3F7D58"),
		okBg:          ui.RGBA(63, 125, 88, 0.12),
		okBorder:      ui.RGBA(63, 125, 88, 0.32),
		warnFg:        ui.Hex("#B07419"),
		warnBg:        ui.RGBA(176, 116, 25, 0.12),
		warnBorder:    ui.RGBA(176, 116, 25, 0.32),
		dangerFg:      ui.Hex("#C94C1D"),
		dangerBg:      ui.RGBA(201, 76, 29, 0.11),
		dangerBorder:  ui.RGBA(201, 76, 29, 0.32),
	}
}

// settingsPageHeading renders the clean 1:1 WebView editorial page heading
// (.settings-page-heading: 22px bold title, 13px muted subtitle, optional right
// actions, and a 1px hairline bottom divider — zero fake top banner bars).
func settingsPageHeading(c *ui.Context, p theme.Palette, title, subtitle string, busy bool, rightActions func()) {
	ui.Row(c).
		Key("settings-page-heading").
		FillWidth().
		Padding(0, 0, 18, 0).
		Margin(0, 0, 6, 0).
		Gap(16).
		AlignItems(ui.End).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Children(func() {
			ui.Column(c).
				Grow(1).
				MinWidth(0).
				Gap(5).
				Children(func() {
					ui.Text(c, title).
						FontSize(22).
						FontWeight(650).
						TextColor(p.Ink)
					if subtitle != "" {
						ui.Text(c, subtitle).
							FontSize(13).
							LineHeight(1.5).
							TextColor(p.Muted)
					}
				})
			if busy || rightActions != nil {
				ui.Row(c).
					Gap(8).
					AlignItems(ui.Center).
					Shrink(0).
					Children(func() {
						if busy {
							theme.LiveSpinner(c, p, 15)
						}
						if rightActions != nil {
							rightActions()
						}
					})
			}
		})
}

// stSettingRow renders a 1:1 WebView .st-setting-row: clean editorial hairline row
// (14px semibold title + 12.5px muted description on left, control on right,
// 18px vertical padding, 1px bottom hairline divider).
func stSettingRow(c *ui.Context, p theme.Palette, key, title, desc string, compact bool, controlFn func()) {
	padY := float32(18)
	if compact {
		padY = 13
	}
	ui.Row(c).
		Key(key).
		FillWidth().
		Padding(padY, 0).
		Gap(20).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Children(func() {
			ui.Column(c).
				Grow(1).
				MinWidth(0).
				Gap(3).
				Children(func() {
					ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(p.Ink)
					if desc != "" {
						ui.Text(c, desc).FontSize(12.5).LineHeight(1.5).TextColor(p.Muted)
					}
				})
			if controlFn != nil {
				ui.Row(c).
					Gap(8).
					AlignItems(ui.Center).
					Shrink(0).
					Children(controlFn)
			}
		})
}

// stSectionBlock renders a 1:1 WebView .st-section-block with hairline bottom
// divider, 15px semibold header, muted subtitle, and optional right actions.
func stSectionBlock(c *ui.Context, p theme.Palette, key, title, subtitle string, rightFn func(), bodyFn func()) {
	ui.Column(c).
		Key(key).
		FillWidth().
		Padding(20, 0, 22, 0).
		Gap(14).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Children(func() {
			if title != "" || rightFn != nil {
				ui.Row(c).
					FillWidth().
					Gap(12).
					AlignItems(ui.Start).
					Children(func() {
						ui.Column(c).
							Grow(1).
							MinWidth(0).
							Gap(3).
							Children(func() {
								if title != "" {
									ui.Text(c, title).FontSize(15).FontWeight(650).TextColor(p.Ink)
								}
								if subtitle != "" {
									ui.Text(c, subtitle).FontSize(12.5).LineHeight(1.5).TextColor(p.Muted)
								}
							})
						if rightFn != nil {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(rightFn)
						}
					})
			}
			if bodyFn != nil {
				bodyFn()
			}
		})
}

// stInlineNotice renders a 1:1 WebView .st-inline-notice recessed callout strip
// with optional right action link (e.g., "在高级配置中查看全部 >").
func stInlineNotice(c *ui.Context, p theme.Palette, key, msg, actionLabel string, onAction func()) {
	st := tokensFor(p)
	row := ui.Row(c).
		Key(key).
		FillWidth().
		Padding(10, 14).
		Gap(12).
		AlignItems(ui.Center).
		Radius(10).
		Background(st.inputBg).
		Border(1, p.Border)
	row.InsetShadow(0, 1, 2, 0, st.wellShadow)
	row.Children(func() {
		if svg := theme.Icon("info"); svg != nil {
			ui.Icon(c, svg).FontSize(14).TextColor(p.Muted).Shrink(0)
		}
		ui.Text(c, msg).FontSize(12.5).LineHeight(1.45).TextColor(p.Muted).Grow(1).MinWidth(0)
		if actionLabel != "" && onAction != nil {
			link := ui.ButtonBase(c.Key(key + "-act")).
				Padding(4, 6).
				Gap(3).
				Radius(6).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(actionLabel).
				Shrink(0)
			fg := p.Ink
			if link.Hovered() {
				fg = st.orangeBar
			}
			link.Children(func() {
				ui.Text(c, actionLabel).FontSize(12.5).FontWeight(550).TextColor(fg).NoWrap()
				if ch := theme.Icon("chevron-right"); ch != nil {
					ui.Icon(c, ch).FontSize(13).TextColor(fg).Shrink(0)
				}
			})
			if link.Clicked() {
				onAction()
			}
		}
	})
}

// braunCard renders a rounded Braun ET66 archival card with hairline border,
// crisp shadow, optional header title/subtitle, and right-aligned actions slot.
func braunCard(c *ui.Context, p theme.Palette, key, title, subtitle string, rightFn func(), bodyFn func()) {
	st := tokensFor(p)
	card := ui.Column(c).
		Key(key).
		FillWidth().
		Padding(16, 18).
		Gap(12).
		Radius(12).
		Background(st.paperBg).
		Border(1, p.Border)
	card.InsetShadow(0, 1, 0, 0, st.keyHighlight).
		Shadow(0, 1, 2, 0, st.cardShadow)

	card.Children(func() {
		if title != "" || rightFn != nil {
			ui.Row(c).
				FillWidth().
				Gap(10).
				AlignItems(ui.Center).
				Children(func() {
					ui.Column(c).
						Grow(1).
						MinWidth(0).
						Gap(2).
						Children(func() {
							if title != "" {
								ui.Text(c, title).
									FontSize(14).
									FontWeight(650).
									TextColor(p.Ink)
							}
							if subtitle != "" {
								ui.Text(c, subtitle).
									FontSize(12).
									LineHeight(1.45).
									TextColor(p.Muted)
							}
						})
					if rightFn != nil {
						ui.Row(c).
							Gap(6).
							AlignItems(ui.Center).
							Shrink(0).
							Children(rightFn)
					}
				})
		}
		if bodyFn != nil {
			bodyFn()
		}
	})
}

// braunRow renders a compact horizontal setting row inside cards.
func braunRow(c *ui.Context, p theme.Palette, key, title, desc string, controlFn func()) {
	st := tokensFor(p)
	ui.Row(c).
		Key(key).
		FillWidth().
		Padding(10, 12).
		Gap(12).
		AlignItems(ui.Center).
		Radius(9).
		Background(st.inputBg).
		Border(1, p.Border).
		Children(func() {
			ui.Column(c).
				Grow(1).
				MinWidth(0).
				Gap(2).
				Children(func() {
					ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Ink)
					if desc != "" {
						ui.Text(c, desc).FontSize(11.5).LineHeight(1.45).TextColor(p.Muted)
					}
				})
			if controlFn != nil {
				ui.Row(c).
					Gap(6).
					AlignItems(ui.Center).
					Shrink(0).
					Children(controlFn)
			}
		})
}

// braunButton renders a tactile Braun ET66 keycap button.
func braunButton(c *ui.Context, p theme.Palette, key string, tone buttonTone, iconName, label string, disabled bool) ui.Element {
	return braunAccessButton(c, p, key, tone, iconName, label, label, disabled)
}

func braunAccessButton(c *ui.Context, p theme.Palette, key string, tone buttonTone, iconName, label, accessLabel string, disabled bool) ui.Element {
	st := tokensFor(p)
	var bg, hoverBg, fg, border ui.Color
	hasBorder := true
	bevel := true
	switch tone {
	case btnPrimary:
		bg = st.obsidianBg
		hoverBg = st.obsidianHover
		fg = st.obsidianInk
		border = st.obsidianBg
		bevel = false
	case btnAccent:
		bg = st.orangeBar
		hoverBg = st.obsidianBg
		fg = ui.Hex("#FFFFFF")
		hasBorder = false
		bevel = false
	case btnDanger:
		bg = st.dangerBg
		hoverBg = st.dangerFg
		fg = st.dangerFg
		border = st.dangerBorder
		bevel = false
	case btnSoft:
		bg = st.inputBg
		hoverBg = st.keyHover
		fg = p.Ink
		border = p.Border
		bevel = false
	default:
		bg = st.keyBg
		hoverBg = st.keyHover
		fg = p.Ink
		border = st.keyBorder
	}
	if disabled {
		bg = st.inputBg
		fg = p.Subtle
		border = p.Border
		hasBorder = true
		bevel = false
	}

	el := ui.ButtonBase(c.Key(key)).
		Height(30).
		Padding(0, 11).
		Gap(5).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Radius(7).
		Background(bg).
		Label(accessLabel).
		Disabled(disabled).
		Shrink(0)
	if hasBorder {
		if bevel {
			el.BorderWidth(1, 1, 2, 1).BorderColor(border)
		} else {
			el.Border(1, border)
		}
	}
	if !disabled {
		el.Cursor(ui.CursorPointer)
		if bevel {
			el.InsetShadow(0, 1, 0, 0, st.keyHighlight).Shadow(0, 1, 2, 0, st.keyShadow)
		}
		if el.Hovered() {
			el.Background(hoverBg)
			if tone == btnDanger {
				fg = ui.Hex("#FFFFFF")
			} else if hasBorder {
				el.BorderColor(p.BorderStrong)
			}
		}
	}
	el.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(c, svg).FontSize(13).TextColor(fg).Shrink(0)
			}
		}
		if label != "" {
			t := ui.Text(c, label).FontSize(12).TextColor(fg).NoWrap()
			if tone == btnPrimary || tone == btnAccent {
				t.FontWeight(650)
			} else {
				t.FontWeight(550)
			}
		}
	})
	return el
}

// braunSwitch renders a tactile Braun ET66 toggle switch. Returns true when toggled.
func braunSwitch(c *ui.Context, p theme.Palette, key, label string, checked, disabled bool) bool {
	st := tokensFor(p)
	trackBg := st.troughBg
	trackBorder := st.keyBorder
	if checked {
		trackBg = st.orangeBar
		trackBorder = st.orangeBar
	}
	if disabled {
		trackBg = st.inputBg
		trackBorder = p.Border
	}

	btn := ui.ButtonBase(c.Key(key)).
		Height(22).
		Width(40).
		Padding(2).
		AlignItems(ui.Center).
		Radius(11).
		Background(trackBg).
		Border(1, trackBorder).
		Label(label).
		Checked(checked).
		Disabled(disabled).
		Shrink(0)
	if !checked && !disabled {
		btn.InsetShadow(0, 1, 2, 0, st.wellShadow)
	}
	if checked {
		btn.Justify(ui.End)
	} else {
		btn.Justify(ui.Start)
	}
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	btn.Children(func() {
		knobCol := ui.Hex("#FFFFFF")
		if !checked && !p.Dark {
			knobCol = st.keyBg
		}
		if disabled {
			knobCol = p.Subtle
		}
		ui.Box(c).
			Size(16, 16).
			Radius(8).
			Background(knobCol).
			Border(1, p.Border)
	})
	return !disabled && btn.Clicked()
}

// braunSegmented renders a recessed Braun segmented control and returns (nextValue, changed).
func braunSegmented(c *ui.Context, p theme.Palette, key string, opts []segOption, current string) (string, bool) {
	return braunSegmentedSized(c, p, key, opts, current, false)
}

func braunSegmentedFullWidth(c *ui.Context, p theme.Palette, key string, opts []segOption, current string) (string, bool) {
	return braunSegmentedSized(c, p, key, opts, current, true)
}

func braunSegmentedSized(c *ui.Context, p theme.Palette, key string, opts []segOption, current string, fullWidth bool) (string, bool) {
	st := tokensFor(p)
	chosen := current
	changed := false
	trough := ui.Row(c).
		Key(key).
		Padding(3).
		Gap(2).
		Radius(9).
		Background(st.troughBg).
		Border(1, st.keyBorder).
		AlignItems(ui.Center)
	trough.InsetShadow(0, 1, 3, 0, st.wellShadow)
	if fullWidth {
		trough.FillWidth()
	} else {
		trough.Shrink(0)
	}
	trough.Children(func() {
		for _, opt := range opts {
			active := opt.Value == current
			item := ui.ButtonBase(c.Key(key + "-" + opt.Value)).
				Height(26).
				Padding(0, 10).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Radius(6).
				Cursor(ui.CursorPointer).
				Label(opt.Label)
			if fullWidth {
				item.Grow(1).MinWidth(0)
			} else {
				item.Shrink(0)
			}
			fg := p.Muted
			if active {
				item.Background(st.keyBg).
					BorderWidth(1, 1, 2, 1).
					BorderColor(st.keyBorder).
					InsetShadow(0, 1, 0, 0, st.keyHighlight).
					Shadow(0, 1, 2, 0, st.keyShadow)
				fg = p.Ink
			} else if item.Hovered() {
				item.Background(st.railHover)
				fg = p.Ink
			}
			item.Children(func() {
				t := ui.Text(c, opt.Label).FontSize(12).TextColor(fg).NoWrap()
				if active {
					t.FontWeight(650)
				} else {
					t.FontWeight(550)
				}
			})
			if item.Clicked() && !active {
				chosen = opt.Value
				changed = true
			}
		}
	})
	return chosen, changed
}

// braunPill renders a crisp status or metadata pill badge.
func braunPill(c *ui.Context, bg, fg, border ui.Color, dotColor *ui.Color, text string) {
	row := ui.Row(c).
		Height(22).
		Padding(0, 9).
		Gap(5).
		AlignItems(ui.Center).
		Radius(99).
		Background(bg).
		Shrink(0)
	if border != (ui.Color{}) {
		row.Border(1, border)
	}
	row.Children(func() {
		if dotColor != nil {
			theme.StatusDot(c, *dotColor, 6)
		}
		ui.Text(c, text).FontSize(11).FontWeight(550).TextColor(fg).NoWrap()
	})
}

// braunFieldInput renders a labeled single-line Braun recessed input well.
func braunFieldInput(c *ui.Context, p theme.Palette, key, label, placeholder string, val *string, password bool) ui.Element {
	st := tokensFor(p)
	var in ui.Element
	ui.Column(c).
		Key(key + "-wrap").
		Grow(1).
		MinWidth(140).
		Gap(4).
		Children(func() {
			if label != "" {
				ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(p.Muted)
			}
			well := ui.Row(c).
				FillWidth().
				Height(32).
				Padding(0, 10).
				AlignItems(ui.Center).
				Radius(8).
				Background(st.inputBg).
				Border(1, p.BorderStrong)
			well.InsetShadow(0, 1, 2, 0, st.wellShadow)
			well.Children(func() {
				in = ui.TextInputBase(c.Key(key), val).
					Grow(1).
					MinWidth(0).
					Placeholder(placeholder).
					Label(firstNonEmpty(label, placeholder, key)).
					FontSize(12.5).
					TextColor(p.Ink).
					PlaceholderColor(p.Subtle)
				if password {
					in.Password()
				}
			})
		})
	return in
}

// braunTextArea renders a labeled multi-line Braun recessed input well.
func braunTextArea(c *ui.Context, p theme.Palette, key, label, placeholder string, val *string, minH float32) ui.Element {
	st := tokensFor(p)
	if minH <= 0 {
		minH = 74
	}
	var area ui.Element
	ui.Column(c).
		Key(key + "-wrap").
		FillWidth().
		Gap(4).
		Children(func() {
			if label != "" {
				ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(p.Muted)
			}
			well := ui.Box(c).
				FillWidth().
				MinHeight(minH).
				Padding(8, 10).
				Radius(8).
				Background(st.inputBg).
				Border(1, p.BorderStrong)
			well.InsetShadow(0, 1, 2, 0, st.wellShadow)
			well.Children(func() {
				area = ui.TextAreaBase(c.Key(key), val).
					FillWidth().
					MinHeight(minH - 16).
					Placeholder(placeholder).
					Label(firstNonEmpty(label, placeholder, key)).
					FontSize(12.5).
					LineHeight(1.5).
					TextColor(p.Ink).
					PlaceholderColor(p.Subtle)
			})
		})
	return area
}

// braunBanner renders a compact info / success / warning / error callout banner.
func braunBanner(c *ui.Context, p theme.Palette, key, kind, msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	st := tokensFor(p)
	bg := p.BlueSoft
	fg := p.Blue
	border := p.Blue
	icon := "info"
	switch kind {
	case "error":
		bg = st.dangerBg
		fg = st.dangerFg
		border = st.dangerBorder
		icon = "alert-triangle"
	case "warn":
		bg = st.warnBg
		fg = st.warnFg
		border = st.warnBorder
		icon = "alert-triangle"
	case "success":
		bg = st.okBg
		fg = st.okFg
		border = st.okBorder
		icon = "check-circle"
	}
	ui.Row(c).
		Key(key).
		FillWidth().
		Padding(9, 12).
		Gap(8).
		AlignItems(ui.Center).
		Radius(9).
		Background(bg).
		Border(1, border).
		Children(func() {
			if svg := theme.Icon(icon); svg != nil {
				ui.Icon(c, svg).FontSize(14).TextColor(fg).Shrink(0)
			}
			ui.Text(c, msg).FontSize(12).LineHeight(1.45).TextColor(p.Ink).Grow(1).MinWidth(0)
		})
}

// braunMetricCard renders a single Braun ET66 instrumentation KPI tile with top-right status dot.
func braunMetricCard(c *ui.Context, p theme.Palette, key, label, value, sub string, accent ui.Color) {
	st := tokensFor(p)
	dotCol := accent
	if accent == (ui.Color{}) {
		accent = p.Ink
		dotCol = p.Subtle
	}
	card := ui.Column(c).
		Key(key).
		Grow(1).
		MinWidth(145).
		Padding(12, 14).
		Gap(4).
		Radius(10).
		Background(st.paperBg).
		Border(1, p.Border)
	card.Shadow(0, 1, 2, 0, st.cardShadow)
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(11.5).FontWeight(550).TextColor(p.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			theme.StatusDot(c, dotCol, 7)
		})
		ui.Text(c, value).Font("monospace").FontSize(18).Bold().TextColor(p.Ink).NoWrap()
		if sub != "" {
			ui.Text(c, sub).FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
		}
	})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func splitCommaList(raw string) []string {
	raw = strings.ReplaceAll(raw, "，", ",")
	raw = strings.ReplaceAll(raw, "\n", ",")
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool)
	for _, part := range parts {
		s := strings.TrimSpace(part)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func mapString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch t := v.(type) {
			case string:
				if s := strings.TrimSpace(t); s != "" {
					return s
				}
			case fmt.Stringer:
				if s := strings.TrimSpace(t.String()); s != "" {
					return s
				}
			case float64:
				return strconv.FormatFloat(t, 'f', -1, 64)
			case int:
				return strconv.Itoa(t)
			case bool:
				return strconv.FormatBool(t)
			}
		}
	}
	return ""
}

func mapBool(m map[string]any, keys ...string) (bool, bool) {
	if m == nil {
		return false, false
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if b, ok := v.(bool); ok {
				return b, true
			}
		}
	}
	return false, false
}

func mapFloat(m map[string]any, keys ...string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch t := v.(type) {
			case float64:
				return t, true
			case float32:
				return float64(t), true
			case int:
				return float64(t), true
			case int64:
				return float64(t), true
			case string:
				if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
					return f, true
				}
			}
		}
	}
	return 0, false
}

func mapSubMap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if sub, ok := m[key].(map[string]any); ok {
		return sub
	}
	return nil
}

func mapStringSlice(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch t := raw.(type) {
	case []string:
		return append([]string(nil), t...)
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func maskSecretToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "未配置"
	}
	if len(s) <= 8 {
		return "••••••••"
	}
	return s[:4] + "••••" + s[len(s)-4:]
}
