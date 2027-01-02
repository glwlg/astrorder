package settings

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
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
	paperBg       style.Color
	railBg        style.Color
	railHover     style.Color
	troughBg      style.Color
	inputBg       style.Color
	rim           style.Color
	keyBg         style.Color
	keyHover      style.Color
	keyBorder     style.Color
	keyBottom     style.Color
	keyHighlight  style.Color
	keyShadow     style.Color
	wellShadow    style.Color
	cardShadow    style.Color
	obsidianBg    style.Color
	obsidianHover style.Color
	obsidianInk   style.Color
	orangeBar     style.Color
	okFg          style.Color
	okBg          style.Color
	okBorder      style.Color
	warnFg        style.Color
	warnBg        style.Color
	warnBorder    style.Color
	dangerFg      style.Color
	dangerBg      style.Color
	dangerBorder  style.Color
}

func tokensFor(p theme.Palette) settingsTokens {
	if p.Dark {
		return settingsTokens{
			paperBg:       style.Hex("#1B1C20"),
			railBg:        style.Hex("#16171B"),
			railHover:     style.Hex("#202228"),
			troughBg:      style.Hex("#111216"),
			inputBg:       style.Hex("#24262B"),
			rim:           style.Hex("#2C2F37"),
			keyBg:         style.Hex("#272A31"),
			keyHover:      style.Hex("#30343D"),
			keyBorder:     style.Hex("#3A3E48"),
			keyBottom:     style.Hex("#121317"),
			keyHighlight:  style.RGBA(255, 255, 255, 0.08),
			keyShadow:     style.RGBA(0, 0, 0, 0.42),
			wellShadow:    style.RGBA(0, 0, 0, 0.40),
			cardShadow:    style.RGBA(0, 0, 0, 0.36),
			obsidianBg:    style.Hex("#E8E5DC"),
			obsidianHover: style.Hex("#F3F1EA"),
			obsidianInk:   style.Hex("#17181C"),
			orangeBar:     style.Hex("#EC753D"),
			okFg:          style.Hex("#74B88C"),
			okBg:          style.RGBA(116, 184, 140, 0.14),
			okBorder:      style.RGBA(116, 184, 140, 0.34),
			warnFg:        style.Hex("#E5B25D"),
			warnBg:        style.RGBA(229, 178, 93, 0.14),
			warnBorder:    style.RGBA(229, 178, 93, 0.34),
			dangerFg:      style.Hex("#F07D4B"),
			dangerBg:      style.RGBA(240, 125, 75, 0.15),
			dangerBorder:  style.RGBA(240, 125, 75, 0.34),
		}
	}
	return settingsTokens{
		paperBg:       style.Hex("#FBFAF7"),
		railBg:        style.Hex("#ECEAE1"),
		railHover:     style.Hex("#F6F4ED"),
		troughBg:      style.Hex("#DEDCD2"),
		inputBg:       style.Hex("#F0EFE9"),
		rim:           style.Hex("#CBC8BC"),
		keyBg:         style.Hex("#FCFBF8"),
		keyHover:      style.Hex("#FFFFFF"),
		keyBorder:     style.Hex("#CFCCC1"),
		keyBottom:     style.Hex("#BAB6AA"),
		keyHighlight:  style.RGBA(255, 255, 255, 0.88),
		keyShadow:     style.RGBA(24, 23, 19, 0.09),
		wellShadow:    style.RGBA(24, 23, 19, 0.08),
		cardShadow:    style.RGBA(24, 23, 19, 0.07),
		obsidianBg:    style.Hex("#24262B"),
		obsidianHover: style.Hex("#30333A"),
		obsidianInk:   style.Hex("#FBFAF7"),
		orangeBar:     style.Hex("#DC6028"),
		okFg:          style.Hex("#3F7D58"),
		okBg:          style.RGBA(63, 125, 88, 0.12),
		okBorder:      style.RGBA(63, 125, 88, 0.32),
		warnFg:        style.Hex("#B07419"),
		warnBg:        style.RGBA(176, 116, 25, 0.12),
		warnBorder:    style.RGBA(176, 116, 25, 0.32),
		dangerFg:      style.Hex("#C94C1D"),
		dangerBg:      style.RGBA(201, 76, 29, 0.11),
		dangerBorder:  style.RGBA(201, 76, 29, 0.32),
	}
}

// settingsPageHeading renders the clean 1:1 WebView editorial page heading
// (.settings-page-heading: 22px bold title, 13px muted subtitle, optional right
// actions, and a 1px hairline bottom divider — zero fake top banner bars).
func settingsPageHeading(p theme.Palette, title, subtitle string, busy bool, rightActions func()) {
	ui.Row().
		Key("settings-page-heading").
		Style(style.Width(style.Fill), style.Padding(0, 0, 18, 0), style.Margin(0, 0, 6, 0), style.Gap(16), style.Align(style.End), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Column().
				Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).
				Children(func() {
					ui.Text(title).
						Style(style.FontSize(22), style.FontWeight(650), style.TextColor(p.Ink))
					if subtitle != "" {
						ui.Text(subtitle).
							Style(style.FontSize(13), style.LineHeight(1.5), style.TextColor(p.Muted))
					}
				})
			if busy || rightActions != nil {
				ui.Row().
					Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).
					Children(func() {
						if busy {
							theme.LiveSpinner(p, 15)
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
func stSettingRow(p theme.Palette, key, title, desc string, compact bool, controlFn func()) {
	padY := float32(18)
	if compact {
		padY = 13
	}
	ui.Row().
		Key(key).
		Style(style.Width(style.Fill), style.Padding(padY, 0), style.Gap(20), style.Align(style.Center), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Column().
				Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).
				Children(func() {
					ui.Text(title).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(p.Ink))
					if desc != "" {
						ui.Text(desc).Style(style.FontSize(12.5), style.LineHeight(1.5), style.TextColor(p.Muted))
					}
				})
			if controlFn != nil {
				ui.Row().
					Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).
					Children(controlFn)
			}
		})
}

// stSectionBlock renders a 1:1 WebView .st-section-block with hairline bottom
// divider, 15px semibold header, muted subtitle, and optional right actions.
func stSectionBlock(p theme.Palette, key, title, subtitle string, rightFn func(), bodyFn func()) {
	ui.Column().
		Key(key).
		Style(style.Width(style.Fill), style.Padding(20, 0, 22, 0), style.Gap(14), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if title != "" || rightFn != nil {
				ui.Row().
					Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).
					Children(func() {
						ui.Column().
							Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).
							Children(func() {
								if title != "" {
									ui.Text(title).Style(style.FontSize(15), style.FontWeight(650), style.TextColor(p.Ink))
								}
								if subtitle != "" {
									ui.Text(subtitle).Style(style.FontSize(12.5), style.LineHeight(1.5), style.TextColor(p.Muted))
								}
							})
						if rightFn != nil {
							ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(rightFn)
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
func stInlineNotice(p theme.Palette, key, msg, actionLabel string, onAction func()) {
	st := tokensFor(p)
	row := ui.Row().
		Key(key).
		Style(
			style.Width(style.Fill), style.Padding(10, 14), style.Gap(12), style.Align(style.Center),
			style.Radius(10), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(p.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
		)
	row.Children(func() {
		if svg := theme.Icon("info"); svg != nil {
			ui.Icon(svg).Style(style.FontSize(14), style.TextColor(p.Muted), style.NoShrink(true))
		}
		ui.Text(msg).Style(style.FontSize(12.5), style.LineHeight(1.45), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0))
		if actionLabel != "" && onAction != nil {
			link := ui.ButtonBase().Key(key+"-act").
				Style(
					style.Padding(4, 6), style.Gap(3), style.Radius(6),
					style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true),
					style.TextColor(p.Ink),
					style.Hover(style.TextColor(st.orangeBar)),
				).Label(actionLabel)
			link.Children(func() {
				ui.Text(actionLabel).Style(style.FontSize(12.5), style.FontWeight(550), style.NoWrap(true))
				if ch := theme.Icon("chevron-right"); ch != nil {
					ui.Icon(ch).Style(style.FontSize(13), style.NoShrink(true))
				}
			})
			link.OnClick(func() {
				onAction()
			})
		}
	})
}

// braunCard renders a rounded Braun ET66 archival card with hairline border,
// crisp shadow, optional header title/subtitle, and right-aligned actions slot.
func braunCard(p theme.Palette, key, title, subtitle string, rightFn func(), bodyFn func()) {
	st := tokensFor(p)
	card := ui.Column().
		Key(key).
		Style(
			style.Width(style.Fill), style.Padding(16, 18), style.Gap(12), style.Radius(12),
			style.Background(st.paperBg), style.BorderWidth(1), style.BorderColor(p.Border),
			style.Shadow(
				style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
				style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow},
			),
		)

	card.Children(func() {
		if title != "" || rightFn != nil {
			ui.Row().
				Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).
				Children(func() {
					ui.Column().
						Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).
						Children(func() {
							if title != "" {
								ui.Text(title).
									Style(style.FontSize(14), style.FontWeight(650), style.TextColor(p.Ink))
							}
							if subtitle != "" {
								ui.Text(subtitle).
									Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Muted))
							}
						})
					if rightFn != nil {
						ui.Row().
							Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).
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
func braunRow(p theme.Palette, key, title, desc string, controlFn func()) {
	st := tokensFor(p)
	ui.Row().
		Key(key).
		Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(12), style.Align(style.Center), style.Radius(9), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			ui.Column().
				Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).
				Children(func() {
					ui.Text(title).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Ink))
					if desc != "" {
						ui.Text(desc).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Muted))
					}
				})
			if controlFn != nil {
				ui.Row().
					Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).
					Children(controlFn)
			}
		})
}

// braunButton renders a tactile Braun ET66 keycap button.
func braunButton[V ui.BoolValue](p theme.Palette, key string, tone buttonTone, iconName, label string, disabled V) ui.Element {
	return braunAccessButton(p, key, tone, iconName, label, label, disabled)
}

func braunAccessButton[V ui.BoolValue](p theme.Palette, key string, tone buttonTone, iconName, label, accessLabel string, disabled V) ui.Element {
	st := tokensFor(p)
	var bg, hoverBg, fg, border style.Color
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
		fg = style.Hex("#FFFFFF")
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

	attrs := []style.Attr{
		style.Height(30),
		style.Padding(0, 11),
		style.Gap(5),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Radius(7),
		style.Background(bg),
		style.TextColor(fg),
		style.NoShrink(true),
		style.Cursor(style.CursorPointer),
	}
	if hasBorder {
		if bevel {
			attrs = append(attrs, style.BorderWidth(1, 1, 2, 1), style.BorderColor(border))
		} else {
			attrs = append(attrs, style.BorderWidth(1), style.BorderColor(border))
		}
	}
	if bevel {
		attrs = append(attrs, style.Shadow(
			style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
			style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
		))
	}

	hoverAttrs := []style.Attr{style.Background(hoverBg)}
	if tone == btnDanger {
		hoverAttrs = append(hoverAttrs, style.TextColor(style.Hex("#FFFFFF")))
	} else if hasBorder {
		hoverAttrs = append(hoverAttrs, style.BorderColor(p.BorderStrong))
	}
	attrs = append(attrs, style.Hover(hoverAttrs...))

	attrs = append(attrs, style.Disabled(
		style.Background(st.inputBg),
		style.TextColor(p.Subtle),
		style.BorderWidth(1),
		style.BorderColor(p.Border),
		style.Shadow(style.BoxShadow{}),
		style.Cursor(style.CursorDefault),
	))

	el := ui.ButtonBase().Key(key).
		Style(attrs...).
		Label(accessLabel).
		Disabled(disabled)

	fw := style.Weight(550)
	if tone == btnPrimary || tone == btnAccent {
		fw = 650
	}
	el.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(style.FontSize(13), style.NoShrink(true))
			}
		}
		if label != "" {
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(fw), style.NoWrap(true))
		}
	})
	return el
}

// braunSwitch renders a tactile Braun ET66 toggle switch and invokes onToggle on click.
func braunSwitch(p theme.Palette, key, label string, checked, disabled bool, onToggle func()) {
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

	justify := style.Start
	if checked {
		justify = style.End
	}
	attrs := []style.Attr{
		style.Height(22), style.Width(40), style.Padding(2),
		style.Align(style.Center), style.Justify(justify),
		style.Radius(11), style.Background(trackBg),
		style.BorderWidth(1), style.BorderColor(trackBorder),
		style.NoShrink(true),
	}
	if !checked && !disabled {
		attrs = append(attrs, style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}))
	}
	if !disabled {
		attrs = append(attrs, style.Cursor(style.CursorPointer))
	}

	btn := ui.ButtonBase().Key(key).
		Style(attrs...).
		Label(label).
		Checked(checked).
		Disabled(disabled)

	btn.Children(func() {
		knobCol := style.Hex("#FFFFFF")
		if !checked && !p.Dark {
			knobCol = st.keyBg
		}
		if disabled {
			knobCol = p.Subtle
		}
		ui.Box().
			Style(style.Width(16), style.Height(16), style.Radius(8), style.Background(knobCol), style.BorderWidth(1), style.BorderColor(p.Border))
	})
	if !disabled && onToggle != nil {
		btn.OnClick(onToggle)
	}
}

// braunSegmented renders a recessed Braun segmented control and invokes onChange when a different option is clicked.
func braunSegmented(p theme.Palette, key string, opts []segOption, current string, onChange func(string)) {
	braunSegmentedSized(p, key, opts, current, false, onChange)
}

func braunSegmentedFullWidth(p theme.Palette, key string, opts []segOption, current string, onChange func(string)) {
	braunSegmentedSized(p, key, opts, current, true, onChange)
}

func braunSegmentedSized(p theme.Palette, key string, opts []segOption, current string, fullWidth bool, onChange func(string)) {
	st := tokensFor(p)
	troughAttrs := []style.Attr{
		style.Padding(3), style.Gap(2), style.Radius(9),
		style.Background(st.troughBg), style.BorderWidth(1), style.BorderColor(st.keyBorder),
		style.Align(style.Center),
		style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: st.wellShadow, Inset: true}),
	}
	if fullWidth {
		troughAttrs = append(troughAttrs, style.Width(style.Fill))
	} else {
		troughAttrs = append(troughAttrs, style.NoShrink(true))
	}
	trough := ui.Row().Key(key).Style(troughAttrs...)
	trough.Children(func() {
		for _, opt := range opts {
			opt := opt
			active := opt.Value == current
			itemAttrs := []style.Attr{
				style.Height(26), style.Padding(0, 10),
				style.Align(style.Center), style.Justify(style.Center),
				style.Radius(6), style.Cursor(style.CursorPointer),
			}
			if fullWidth {
				itemAttrs = append(itemAttrs, style.Grow(1), style.MinWidth(0))
			} else {
				itemAttrs = append(itemAttrs, style.NoShrink(true))
			}
			fw := style.Weight(550)
			if active {
				itemAttrs = append(itemAttrs,
					style.Background(st.keyBg),
					style.BorderWidth(1, 1, 2, 1),
					style.BorderColor(st.keyBorder),
					style.Shadow(
						style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
						style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
					),
					style.TextColor(p.Ink),
				)
				fw = 650
			} else {
				itemAttrs = append(itemAttrs,
					style.TextColor(p.Muted),
					style.Hover(style.Background(st.railHover), style.TextColor(p.Ink)),
				)
			}
			item := ui.ButtonBase().Key(key + "-" + opt.Value).
				Style(itemAttrs...).
				Label(opt.Label)
			item.Children(func() {
				ui.Text(opt.Label).Style(style.FontSize(12), style.FontWeight(fw), style.NoWrap(true))
			})
			if !active && onChange != nil {
				item.OnClick(func() {
					onChange(opt.Value)
				})
			}
		}
	})
}

// braunPill renders a crisp status or metadata pill badge.
func braunPill(bg, fg, border style.Color, dotColor *style.Color, text string) {
	attrs := []style.Attr{
		style.Height(22), style.Padding(0, 9), style.Gap(5),
		style.Align(style.Center), style.Radius(99), style.Background(bg), style.NoShrink(true),
	}
	if border != (style.Color{}) {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(border))
	}
	row := ui.Row().Style(attrs...)
	row.Children(func() {
		if dotColor != nil {
			theme.StatusDot(*dotColor, 6)
		}
		ui.Text(text).Style(style.FontSize(11), style.FontWeight(550), style.TextColor(fg), style.NoWrap(true))
	})
}

// braunFieldInput renders a labeled single-line Braun recessed input well.
func braunFieldInput(p theme.Palette, key, label, placeholder string, val *string, password bool, onChange ...func()) *ui.TextInputElement {
	st := tokensFor(p)
	initial := ""
	if val != nil {
		initial = *val
	}
	sig := ui.NewSignal(initial)
	var ti *ui.TextInputElement
	ui.Column().
		Key(key+"-wrap").
		Style(style.Grow(1), style.MinWidth(140), style.Gap(4)).
		Children(func() {
			if label != "" {
				ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
			}
			well := ui.Row().
				Style(
					style.Width(style.Fill), style.Height(32), style.Padding(0, 10), style.Align(style.Center),
					style.Radius(8), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
					style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
				)
			well.Children(func() {
				ti = ui.TextInputBase(sig).Placeholder(placeholder)
				if password {
					ti.Password(true)
				}
				ti.OnChange(func() {
					if val != nil {
						*val = sig.Peek()
					}
					for _, fn := range onChange {
						if fn != nil {
							fn()
						}
					}
				})
				ti.Key(key).
					Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle)).
					Label(firstNonEmpty(label, placeholder, key))
			})
		})
	return ti
}

// braunTextArea renders a labeled multi-line Braun recessed input well.
func braunTextArea(p theme.Palette, key, label, placeholder string, val *string, minH float32, onChange ...func()) *ui.TextAreaElement {
	st := tokensFor(p)
	if minH <= 0 {
		minH = 74
	}
	initial := ""
	if val != nil {
		initial = *val
	}
	sig := ui.NewSignal(initial)
	var ta *ui.TextAreaElement
	ui.Column().
		Key(key+"-wrap").
		Style(style.Width(style.Fill), style.Gap(4)).
		Children(func() {
			if label != "" {
				ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
			}
			well := ui.Box().
				Style(
					style.Width(style.Fill), style.MinHeight(minH), style.Padding(8, 10),
					style.Radius(8), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
					style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
				)
			well.Children(func() {
				ta = ui.TextAreaBase(sig).Placeholder(placeholder)
				ta.OnChange(func() {
					if val != nil {
						*val = sig.Peek()
					}
					for _, fn := range onChange {
						if fn != nil {
							fn()
						}
					}
				})
				ta.Key(key).
					Style(style.Width(style.Fill), style.MinHeight(minH-16), style.FontSize(12.5), style.LineHeight(1.5), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle)).
					Label(firstNonEmpty(label, placeholder, key))
			})
		})
	return ta
}

// braunBanner renders a compact info / success / warning / error callout banner.
func braunBanner(p theme.Palette, key, kind, msg string) {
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
	ui.Row().
		Key(key).
		Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(9), style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).
		Children(func() {
			if svg := theme.Icon(icon); svg != nil {
				ui.Icon(svg).Style(style.FontSize(14), style.TextColor(fg), style.NoShrink(true))
			}
			ui.Text(msg).Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
		})
}

// braunMetricCard renders a single Braun ET66 instrumentation KPI tile with top-right status dot.
func braunMetricCard(p theme.Palette, key, label, value, sub string, accent style.Color) {
	st := tokensFor(p)
	dotCol := accent
	if accent == (style.Color{}) {
		accent = p.Ink
		dotCol = p.Subtle
	}
	card := ui.Column().
		Key(key).
		Style(
			style.Grow(1), style.MinWidth(145), style.Padding(12, 14), style.Gap(4),
			style.Radius(10), style.Background(st.paperBg), style.BorderWidth(1), style.BorderColor(p.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow}),
		)
	card.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			theme.StatusDot(dotCol, 7)
		})
		ui.Text(value).Style(style.Font("monospace"), style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(p.Ink), style.NoWrap(true))
		if sub != "" {
			ui.Text(sub).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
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
