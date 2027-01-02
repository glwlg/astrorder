// Package theme implements the Braun ET66 Light & Dark design system,
// reading-column geometry, and embedded icon registries for Astrorder MyGo.
package theme

import (
	"math"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Exact layout metrics matching frontend/src/brightWorkbench.css.
const (
	MaxReadingWidth        float32 = 1280 // matches --astr-reading-width: 1280px
	ReadingGutter          float32 = 48   // 24px horizontal breathing gutter on each side
	NavRailWidth           float32 = 64
	SidebarWidth           float32 = 272
	SidecarDefaultWidth    float32 = 540
	SidecarMinWidth        float32 = 300
	SidecarMaxWidth        float32 = 2400
	ChatMinSplitWidth      float32 = 360
	ChatHeaderHeight       float32 = 60
	ComposerMinInputHeight float32 = 52
	ComposerMaxInputHeight float32 = 180
	PickerMaxHeight        float32 = 268
)

// Palette defines the complete Braun ET66 surface, ink, semantic accent,
// chat bubble, code block, and LCD meter color tokens.
type Palette struct {
	Dark bool

	// Primary surfaces
	CanvasBg   style.Color // Main workbench canvas (#F5F4F0 light / #131416 dark)
	SidebarBg  style.Color // Session sidebar chassis (#ECEAE4 light / #181A1E dark)
	NavRailBg  style.Color // Far-left navigation rail (#E4E2D8 light / #111215 dark)
	CardBg     style.Color // Elevated card / keycap surface (#FFFFFF light / #1E2025 dark)
	CardHover  style.Color // Hovered keycap / row surface
	CardActive style.Color // Active pressed keycap surface
	WellBg     style.Color // Recessed input well / segmented trough
	SelectedBg style.Color // Selected session / menu option highlight

	// Hairlines & borders
	Border       style.Color
	BorderStrong style.Color

	// Ink / Typography
	Ink    style.Color // Primary foreground ink
	Muted  style.Color // Secondary metadata ink
	Subtle style.Color // Tertiary / placeholder ink

	// Braun & semantic accents
	Orange      style.Color // Braun ET66 orange (#D9531E light / #EC753D dark)
	OrangeSoft  style.Color
	Emerald     style.Color // Success / completed / insertions (#2B7A4B light / #5AC485 dark)
	EmeraldSoft style.Color
	Amber       style.Color // Warning / waiting / tight quota
	AmberSoft   style.Color
	Red         style.Color // Error / failed / deletions
	RedSoft     style.Color
	Blue        style.Color // Active pulse / links / unread dot
	BlueSoft    style.Color
	Violet      style.Color // Noosphere / running accent
	VioletSoft  style.Color

	// Chat, code & LCD meters
	CodeBg           style.Color
	CodeBorder       style.Color
	UserBubbleBg     style.Color
	UserBubbleBorder style.Color
	QuoteBg          style.Color
	QuoteBar         style.Color
	LCDBg            style.Color // Dark Braun ET66 LCD readout capsule
	LCDInk           style.Color
	LCDMuted         style.Color

	// Primary action button & overlays
	SubmitBg        style.Color
	SubmitDisabled  style.Color
	SubmitInk       style.Color
	OverlayBackdrop style.Color
	ToastBg         style.Color
	ToastInk        style.Color
}

// Light returns the Braun ET66 Light workbench palette.
func Light() Palette {
	return Palette{
		Dark:             false,
		CanvasBg:         style.Hex("#F5F4F0"),
		SidebarBg:        style.Hex("#ECEAE4"),
		NavRailBg:        style.Hex("#E4E2D8"),
		CardBg:           style.Hex("#FFFFFF"),
		CardHover:        style.Hex("#F3F1EA"),
		CardActive:       style.Hex("#FAF9F5"),
		WellBg:           style.Hex("#E4E2D9"),
		SelectedBg:       style.Hex("#EAE7DD"),
		Border:           style.Hex("#DCDAD0"),
		BorderStrong:     style.Hex("#C9C6BA"),
		Ink:              style.Hex("#1F2126"),
		Muted:            style.Hex("#5D6169"),
		Subtle:           style.Hex("#8B8E96"),
		Orange:           style.Hex("#D9531E"),
		OrangeSoft:       style.RGBA(217, 83, 30, 0.13),
		Emerald:          style.Hex("#2B7A4B"),
		EmeraldSoft:      style.RGBA(43, 122, 75, 0.13),
		Amber:            style.Hex("#B07419"),
		AmberSoft:        style.RGBA(176, 116, 25, 0.13),
		Red:              style.Hex("#C94228"),
		RedSoft:          style.RGBA(201, 66, 40, 0.13),
		Blue:             style.Hex("#2563EB"),
		BlueSoft:         style.RGBA(37, 99, 235, 0.12),
		Violet:           style.Hex("#7540BD"),
		VioletSoft:       style.RGBA(117, 64, 189, 0.12),
		CodeBg:           style.Hex("#EEECE5"),
		CodeBorder:       style.Hex("#DBD8CE"),
		UserBubbleBg:     style.Hex("#EFECE3"),
		UserBubbleBorder: style.Hex("#DBD8CE"),
		QuoteBg:          style.Hex("#EEF2F7"),
		QuoteBar:         style.Hex("#3B82F6"),
		LCDBg:            style.Hex("#1F232A"),
		LCDInk:           style.Hex("#EEF1F6"),
		LCDMuted:         style.Hex("#9EA6B6"),
		SubmitBg:         style.Hex("#1F232A"),
		SubmitDisabled:   style.Hex("#DFDCD2"),
		SubmitInk:        style.Hex("#FFFFFF"),
		OverlayBackdrop:  style.RGBA(15, 17, 21, 0.72),
		ToastBg:          style.Hex("#1F232A"),
		ToastInk:         style.Hex("#F5F4F0"),
	}
}

// Dark returns the Braun ET66 Dark workbench palette.
func Dark() Palette {
	return Palette{
		Dark:             true,
		CanvasBg:         style.Hex("#131416"),
		SidebarBg:        style.Hex("#181A1E"),
		NavRailBg:        style.Hex("#111215"),
		CardBg:           style.Hex("#1E2025"),
		CardHover:        style.Hex("#262930"),
		CardActive:       style.Hex("#2B2E36"),
		WellBg:           style.Hex("#111216"),
		SelectedBg:       style.Hex("#282B33"),
		Border:           style.Hex("#32353D"),
		BorderStrong:     style.Hex("#464B56"),
		Ink:              style.Hex("#ECEBE6"),
		Muted:            style.Hex("#A4A6AC"),
		Subtle:           style.Hex("#6E727C"),
		Orange:           style.Hex("#EC753D"),
		OrangeSoft:       style.RGBA(236, 117, 61, 0.18),
		Emerald:          style.Hex("#5AC485"),
		EmeraldSoft:      style.RGBA(90, 196, 133, 0.16),
		Amber:            style.Hex("#E5B25D"),
		AmberSoft:        style.RGBA(229, 178, 93, 0.16),
		Red:              style.Hex("#F07D4B"),
		RedSoft:          style.RGBA(240, 125, 75, 0.18),
		Blue:             style.Hex("#60A5FA"),
		BlueSoft:         style.RGBA(96, 165, 250, 0.16),
		Violet:           style.Hex("#BC92FF"),
		VioletSoft:       style.RGBA(188, 146, 255, 0.16),
		CodeBg:           style.Hex("#16181D"),
		CodeBorder:       style.Hex("#2C2F37"),
		UserBubbleBg:     style.Hex("#23262E"),
		UserBubbleBorder: style.Hex("#353944"),
		QuoteBg:          style.Hex("#1C2230"),
		QuoteBar:         style.Hex("#60A5FA"),
		LCDBg:            style.Hex("#0B0C0F"),
		LCDInk:           style.Hex("#E7ECF4"),
		LCDMuted:         style.Hex("#8E96A8"),
		SubmitBg:         style.Hex("#EC753D"),
		SubmitDisabled:   style.Hex("#282B33"),
		SubmitInk:        style.Hex("#FFFFFF"),
		OverlayBackdrop:  style.RGBA(6, 7, 9, 0.82),
		ToastBg:          style.Hex("#262930"),
		ToastInk:         style.Hex("#ECEBE6"),
	}
}

// AccentPresetDefault is the canonical Braun ET66 signal orange preset.
const AccentPresetDefault = "braun-orange"

// AppearanceOptions customizes dark-mode OLED depth and accent color preset
// across all palettes and bound windows.
type AppearanceOptions struct {
	OLEDBlack    bool
	AccentPreset string // braun-orange | graphite | cobalt | emerald | amber | terracotta
}

// NormalizeAccentPreset canonicalizes preset IDs to one of the 6 supported Braun presets.
func NormalizeAccentPreset(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "graphite":
		return "graphite"
	case "cobalt":
		return "cobalt"
	case "emerald":
		return "emerald"
	case "amber":
		return "amber"
	case "terracotta":
		return "terracotta"
	default:
		return AccentPresetDefault
	}
}

type appearanceSub struct {
	ctx *ui.Context
	sig *ui.Signal[uint64]
}

var (
	appearanceMu   sync.Mutex
	appearanceOpts = AppearanceOptions{AccentPreset: AccentPresetDefault}
	appearanceVer  uint64
	appearanceSubs []*appearanceSub
)

// Appearance returns the currently active global OLED & accent preset options.
func Appearance() AppearanceOptions {
	appearanceMu.Lock()
	opts := appearanceOpts
	appearanceMu.Unlock()
	if opts.AccentPreset == "" {
		opts.AccentPreset = AccentPresetDefault
	}
	return opts
}

// SetAppearance updates the global OLED pure-black and accent preset options
// and reactively refreshes every window bound via BindWindowTheme.
func SetAppearance(oledBlack bool, accentPreset string) {
	norm := NormalizeAccentPreset(accentPreset)
	appearanceMu.Lock()
	if appearanceOpts.OLEDBlack == oledBlack && appearanceOpts.AccentPreset == norm {
		appearanceMu.Unlock()
		return
	}
	appearanceOpts = AppearanceOptions{
		OLEDBlack:    oledBlack,
		AccentPreset: norm,
	}
	appearanceVer++
	ver := appearanceVer
	subs := append([]*appearanceSub(nil), appearanceSubs...)
	appearanceMu.Unlock()

	for _, sub := range subs {
		if sub == nil || sub.sig == nil || sub.ctx == nil {
			continue
		}
		s := sub.sig
		v := ver
		sub.ctx.Post(func() {
			s.Set(v)
		})
	}
}

func currentAppearanceVersion() uint64 {
	appearanceMu.Lock()
	v := appearanceVer
	appearanceMu.Unlock()
	return v
}

func subscribeAppearance(c *ui.Context, sig *ui.Signal[uint64]) func() {
	if c == nil || sig == nil {
		return func() {}
	}
	entry := &appearanceSub{ctx: c, sig: sig}
	appearanceMu.Lock()
	appearanceSubs = append(appearanceSubs, entry)
	appearanceMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			appearanceMu.Lock()
			for i, s := range appearanceSubs {
				if s == entry {
					appearanceSubs = append(appearanceSubs[:i], appearanceSubs[i+1:]...)
					break
				}
			}
			appearanceMu.Unlock()
		})
	}
}

func accentColorsForPreset(preset string, dark bool) (accent, soft style.Color, customized bool) {
	switch NormalizeAccentPreset(preset) {
	case "graphite":
		if dark {
			return style.Hex("#A1A7B3"), style.RGBA(161, 167, 179, 0.20), true
		}
		return style.Hex("#2B2E35"), style.RGBA(43, 46, 53, 0.13), true
	case "cobalt":
		if dark {
			return style.Hex("#5B92F8"), style.RGBA(91, 146, 248, 0.20), true
		}
		return style.Hex("#2D6CDF"), style.RGBA(45, 108, 223, 0.13), true
	case "emerald":
		if dark {
			return style.Hex("#4ADE80"), style.RGBA(74, 222, 128, 0.18), true
		}
		return style.Hex("#2F7D57"), style.RGBA(47, 125, 87, 0.13), true
	case "amber":
		if dark {
			return style.Hex("#F59E0B"), style.RGBA(245, 158, 11, 0.20), true
		}
		return style.Hex("#B7791F"), style.RGBA(183, 121, 31, 0.13), true
	case "terracotta":
		if dark {
			return style.Hex("#E06D58"), style.RGBA(224, 109, 88, 0.20), true
		}
		return style.Hex("#B84A39"), style.RGBA(184, 74, 57, 0.13), true
	default:
		return style.Color{}, style.Color{}, false
	}
}

// ForWithOptions returns the Braun ET66 palette customized with OLED pure-black depth
// and the chosen accent preset.
func ForWithOptions(dark bool, opts AppearanceOptions) Palette {
	var p Palette
	if dark {
		p = Dark()
	} else {
		p = Light()
	}
	if dark && opts.OLEDBlack {
		p.CanvasBg = style.Hex("#000000")
		p.NavRailBg = style.Hex("#000000")
		p.SidebarBg = style.Hex("#07080A")
		p.CardBg = style.Hex("#0D0F13")
		p.CardHover = style.Hex("#161920")
		p.CardActive = style.Hex("#1C2029")
		p.WellBg = style.Hex("#050608")
		p.SelectedBg = style.Hex("#1A1E27")
		p.CodeBg = style.Hex("#080A0E")
		p.LCDBg = style.Hex("#000000")
	}
	if accent, soft, custom := accentColorsForPreset(opts.AccentPreset, dark); custom {
		p.Orange = accent
		p.OrangeSoft = soft
		if dark {
			p.SubmitBg = accent
		}
	}
	return p
}

// For returns the Braun ET66 palette for the requested appearance mode,
// incorporating the active global OLED pure-black and accent preset options.
func For(dark bool) Palette {
	return ForWithOptions(dark, Appearance())
}

// ReadingWidth computes the centered chat reading column width implementing
// `--astr-reading-width: 1280px`: min(availW - 48, 1280), clamped to >= 0.
func ReadingWidth(availW float32) float32 {
	if availW <= ReadingGutter {
		return 0
	}
	w := availW - ReadingGutter
	if w > MaxReadingWidth {
		return MaxReadingWidth
	}
	return w
}

// AdaptiveReadingGutter returns total horizontal padding (left + right) for the
// chat stream & composer: full ReadingGutter (48px) at normal desktop widths,
// gracefully tightening when the chat pane narrows beside a wide Sidecar.
func AdaptiveReadingGutter(availW float32) float32 {
	if availW <= 0 || availW >= 620 {
		return ReadingGutter
	}
	if availW >= 480 {
		return 24
	}
	return 16
}

// AdaptiveReadingWidth computes the fluid reading column width using
// AdaptiveReadingGutter so narrow split panes utilize nearly full width while
// wider panes retain the Braun ET66 1280px centered reading rhythm.
func AdaptiveReadingWidth(availW float32) float32 {
	gutter := AdaptiveReadingGutter(availW)
	if availW <= gutter {
		return 0
	}
	w := availW - gutter
	if w > MaxReadingWidth {
		return MaxReadingWidth
	}
	return w
}

// UITheme builds a *ui.Theme aligned to the Braun ET66 palette for c.SetTheme(...).
func UITheme(dark bool) *ui.Theme {
	p := For(dark)
	var base ui.Theme
	if dark {
		base = *ui.DarkTheme()
	} else {
		base = *ui.LightTheme()
	}
	base.Dark = dark
	base.Background = p.CanvasBg
	base.Surface = p.CardBg
	base.SurfaceHover = p.CardHover
	base.SurfacePressed = p.CardActive
	base.Border = p.Border
	base.BorderStrong = p.BorderStrong
	base.Text = p.Ink
	base.TextMuted = p.Muted
	base.Accent = p.Orange
	base.AccentHover = p.Orange.Mix(p.Ink, 0.08)
	base.AccentPressed = p.Orange.Mix(p.Ink, 0.16)
	base.AccentText = style.Hex("#FFFFFF")
	base.Selection = p.SelectedBg
	base.Focus = p.Orange
	base.Danger = p.Red
	base.Warning = p.Amber
	base.Success = p.Emerald
	base.Inverse = p.ToastBg
	base.InverseText = p.ToastInk
	base.MenuHighlight = p.SelectedBg
	base.MenuHighlightText = p.Ink
	base.Radius = 8
	base.FontSize = 14
	return &base
}

// MarkdownTheme builds the ui/markdown Theme aligned to the Braun ET66 palette.
func MarkdownTheme(p Palette) *markdown.Theme {
	return &markdown.Theme{
		FontSize:       14.5,
		LineHeight:     1.72,
		CodeLineHeight: 1.48,
		Text:           p.Ink,
		Muted:          p.Muted,
		Link:           p.Blue,
		Strong:         p.Ink,
		StrongWeight:   660,
		Code:           p.Ink,
		CodeBackground: p.CodeBg,
		CodeSize:       0.86,
		BlockSpacing:   0.72,
		ItemSpacing:    0.28,
	}
}

// EffortColor returns the indicator color for a reasoning effort level.
func EffortColor(effort string) style.Color {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		return style.Hex("#93C5FD")
	case "medium":
		return style.Hex("#60A5FA")
	case "high":
		return style.Hex("#3B82F6")
	case "xhigh":
		return style.Hex("#0066CC")
	case "max":
		return style.Hex("#1E40AF")
	default:
		return style.Hex("#3B82F6")
	}
}

// ProjectTintColor returns the tint color for a project folder appearance color.
// Returns a zero style.Color if colorName is empty or unknown.
func ProjectTintColor(colorName string, dark bool) style.Color {
	k := strings.ToLower(strings.TrimSpace(colorName))
	switch k {
	case "red":
		return style.Hex("#E11D48")
	case "orange":
		return style.Hex("#EA580C")
	case "amber":
		if dark {
			return style.Hex("#FBBF24")
		}
		return style.Hex("#D97706")
	case "yellow":
		return style.Hex("#CA8A04")
	case "lime":
		return style.Hex("#65A30D")
	case "green":
		return style.Hex("#16A34A")
	case "emerald":
		if dark {
			return style.Hex("#34D399")
		}
		return style.Hex("#059669")
	case "teal":
		return style.Hex("#0D9488")
	case "cyan":
		return style.Hex("#0891B2")
	case "sky":
		if dark {
			return style.Hex("#60A5FA")
		}
		return style.Hex("#0284C7")
	case "blue":
		if dark {
			return style.Hex("#60A5FA")
		}
		return style.Hex("#2563EB")
	case "indigo":
		return style.Hex("#4F46E5")
	case "violet":
		if dark {
			return style.Hex("#A78BFA")
		}
		return style.Hex("#7C3AED")
	case "purple":
		return style.Hex("#9333EA")
	case "fuchsia":
		return style.Hex("#C026D3")
	case "pink":
		return style.Hex("#DB2777")
	case "rose":
		if dark {
			return style.Hex("#FB7185")
		}
		return style.Hex("#F43F5E")
	case "slate", "gray":
		if dark {
			return style.Hex("#94A3B8")
		}
		return style.Hex("#64748B")
	case "zinc":
		if dark {
			return style.Hex("#A1A1AA")
		}
		return style.Hex("#71717A")
	case "coral":
		return style.Hex("#F9735B")
	case "salmon":
		return style.Hex("#F47279")
	case "terracotta":
		return style.Hex("#C76B50")
	case "mint":
		return style.Hex("#10B981")
	case "turquoise":
		return style.Hex("#06B6D4")
	case "ocean":
		return style.Hex("#0369A1")
	case "periwinkle":
		return style.Hex("#818CF8")
	case "lavender":
		return style.Hex("#A78BFA")
	case "grape":
		return style.Hex("#A855F7")
	case "berry":
		return style.Hex("#A21CAF")
	case "mulberry":
		return style.Hex("#BE185D")
	case "graphite":
		return style.Hex("#475569")
	default:
		if isValidHexColor(k) {
			return style.Hex(k)
		}
		return style.Color{}
	}
}

func isValidHexColor(s string) bool {
	if !strings.HasPrefix(s, "#") || (len(s) != 4 && len(s) != 7) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Keycap renders a tactile Braun ET66 pill button container with hover, pressed,
// and keyboard focus-visible states.
func Keycap(p Palette, active bool, height float32, fn func()) ui.Element {
	bg := p.CardBg
	border := p.Border
	hoverBg := p.CardHover
	pressedBg := p.CardActive
	if active {
		bg = p.CardActive
		border = p.BorderStrong
		hoverBg = p.CardActive
	}
	el := ui.Row().
		Style(
			style.Height(height),
			style.Padding(0, 9),
			style.Gap(5),
			style.Align(style.Center),
			style.Radius(8),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(border),
			style.Hover(style.Background(hoverBg), style.BorderColor(p.BorderStrong)),
			style.Pressed(style.Background(pressedBg), style.BorderColor(p.BorderStrong)),
			style.FocusVisible(style.BorderColor(p.Orange)),
			style.Disabled(style.Opacity(0.45)),
			style.Cursor(style.CursorPointer),
			style.NoShrink(true),
		)
	el.Children(fn)
	return el
}

// StatusDot renders a solid circular status indicator of the given diameter.
func StatusDot(col style.Color, size float32) {
	ui.Box().Style(style.Width(size), style.Height(size), style.Radius(size/2), style.Background(col), style.NoShrink(true))
}

// LiveSpinner renders a smooth GPU-animated activity spinner.
func LiveSpinner(p Palette, size float32) {
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true)).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx := r.X + r.W/2
		cy := r.Y + r.H/2
		rad := min(r.W, r.H)/2 - 1.5
		if rad <= 0 {
			return
		}
		painter.Border(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, p.BlueSoft, 1.8, rad)
		angle := float64(painter.Now().UnixMilli()%900) / 900.0 * 2 * math.Pi
		dx := float32(math.Cos(angle)) * (rad - 0.5)
		dy := float32(math.Sin(angle)) * (rad - 0.5)
		dotR := float32(2.2)
		painter.Fill(ui.Rect{X: cx + dx - dotR, Y: cy + dy - dotR, W: dotR * 2, H: dotR * 2}, p.Blue, dotR)
		painter.AnimationFrameRate(24)
	})
}
