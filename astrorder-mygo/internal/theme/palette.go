// Package theme implements the Braun ET66 Light & Dark design system,
// reading-column geometry, and embedded icon registries for Astrorder MyGo.
package theme

import (
	"math"
	"strings"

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
	CanvasBg   ui.Color // Main workbench canvas (#F5F4F0 light / #131416 dark)
	SidebarBg  ui.Color // Session sidebar chassis (#ECEAE4 light / #181A1E dark)
	NavRailBg  ui.Color // Far-left navigation rail (#E4E2D8 light / #111215 dark)
	CardBg     ui.Color // Elevated card / keycap surface (#FFFFFF light / #1E2025 dark)
	CardHover  ui.Color // Hovered keycap / row surface
	CardActive ui.Color // Active pressed keycap surface
	WellBg     ui.Color // Recessed input well / segmented trough
	SelectedBg ui.Color // Selected session / menu option highlight

	// Hairlines & borders
	Border       ui.Color
	BorderStrong ui.Color

	// Ink / Typography
	Ink    ui.Color // Primary foreground ink
	Muted  ui.Color // Secondary metadata ink
	Subtle ui.Color // Tertiary / placeholder ink

	// Braun & semantic accents
	Orange      ui.Color // Braun ET66 orange (#D9531E light / #EC753D dark)
	OrangeSoft  ui.Color
	Emerald     ui.Color // Success / completed / insertions (#2B7A4B light / #5AC485 dark)
	EmeraldSoft ui.Color
	Amber       ui.Color // Warning / waiting / tight quota
	AmberSoft   ui.Color
	Red         ui.Color // Error / failed / deletions
	RedSoft     ui.Color
	Blue        ui.Color // Active pulse / links / unread dot
	BlueSoft    ui.Color
	Violet      ui.Color // Noosphere / running accent
	VioletSoft  ui.Color

	// Chat, code & LCD meters
	CodeBg           ui.Color
	CodeBorder       ui.Color
	UserBubbleBg     ui.Color
	UserBubbleBorder ui.Color
	QuoteBg          ui.Color
	QuoteBar         ui.Color
	LCDBg            ui.Color // Dark Braun ET66 LCD readout capsule
	LCDInk           ui.Color
	LCDMuted         ui.Color

	// Primary action button & overlays
	SubmitBg        ui.Color
	SubmitDisabled  ui.Color
	SubmitInk       ui.Color
	OverlayBackdrop ui.Color
	ToastBg         ui.Color
	ToastInk        ui.Color
}

// Light returns the Braun ET66 Light workbench palette.
func Light() Palette {
	return Palette{
		Dark:             false,
		CanvasBg:         ui.Hex("#F5F4F0"),
		SidebarBg:        ui.Hex("#ECEAE4"),
		NavRailBg:        ui.Hex("#E4E2D8"),
		CardBg:           ui.Hex("#FFFFFF"),
		CardHover:        ui.Hex("#F3F1EA"),
		CardActive:       ui.Hex("#FAF9F5"),
		WellBg:           ui.Hex("#E4E2D9"),
		SelectedBg:       ui.Hex("#EAE7DD"),
		Border:           ui.Hex("#DCDAD0"),
		BorderStrong:     ui.Hex("#C9C6BA"),
		Ink:              ui.Hex("#1F2126"),
		Muted:            ui.Hex("#5D6169"),
		Subtle:           ui.Hex("#8B8E96"),
		Orange:           ui.Hex("#D9531E"),
		OrangeSoft:       ui.RGBA(217, 83, 30, 0.13),
		Emerald:          ui.Hex("#2B7A4B"),
		EmeraldSoft:      ui.RGBA(43, 122, 75, 0.13),
		Amber:            ui.Hex("#B07419"),
		AmberSoft:        ui.RGBA(176, 116, 25, 0.13),
		Red:              ui.Hex("#C94228"),
		RedSoft:          ui.RGBA(201, 66, 40, 0.13),
		Blue:             ui.Hex("#2563EB"),
		BlueSoft:         ui.RGBA(37, 99, 235, 0.12),
		Violet:           ui.Hex("#7540BD"),
		VioletSoft:       ui.RGBA(117, 64, 189, 0.12),
		CodeBg:           ui.Hex("#EEECE5"),
		CodeBorder:       ui.Hex("#DBD8CE"),
		UserBubbleBg:     ui.Hex("#EFECE3"),
		UserBubbleBorder: ui.Hex("#DBD8CE"),
		QuoteBg:          ui.Hex("#EEF2F7"),
		QuoteBar:         ui.Hex("#3B82F6"),
		LCDBg:            ui.Hex("#1F232A"),
		LCDInk:           ui.Hex("#EEF1F6"),
		LCDMuted:         ui.Hex("#9EA6B6"),
		SubmitBg:         ui.Hex("#1F232A"),
		SubmitDisabled:   ui.Hex("#DFDCD2"),
		SubmitInk:        ui.Hex("#FFFFFF"),
		OverlayBackdrop:  ui.RGBA(15, 17, 21, 0.72),
		ToastBg:          ui.Hex("#1F232A"),
		ToastInk:         ui.Hex("#F5F4F0"),
	}
}

// Dark returns the Braun ET66 Dark workbench palette.
func Dark() Palette {
	return Palette{
		Dark:             true,
		CanvasBg:         ui.Hex("#131416"),
		SidebarBg:        ui.Hex("#181A1E"),
		NavRailBg:        ui.Hex("#111215"),
		CardBg:           ui.Hex("#1E2025"),
		CardHover:        ui.Hex("#262930"),
		CardActive:       ui.Hex("#2B2E36"),
		WellBg:           ui.Hex("#111216"),
		SelectedBg:       ui.Hex("#282B33"),
		Border:           ui.Hex("#32353D"),
		BorderStrong:     ui.Hex("#464B56"),
		Ink:              ui.Hex("#ECEBE6"),
		Muted:            ui.Hex("#A4A6AC"),
		Subtle:           ui.Hex("#6E727C"),
		Orange:           ui.Hex("#EC753D"),
		OrangeSoft:       ui.RGBA(236, 117, 61, 0.18),
		Emerald:          ui.Hex("#5AC485"),
		EmeraldSoft:      ui.RGBA(90, 196, 133, 0.16),
		Amber:            ui.Hex("#E5B25D"),
		AmberSoft:        ui.RGBA(229, 178, 93, 0.16),
		Red:              ui.Hex("#F07D4B"),
		RedSoft:          ui.RGBA(240, 125, 75, 0.18),
		Blue:             ui.Hex("#60A5FA"),
		BlueSoft:         ui.RGBA(96, 165, 250, 0.16),
		Violet:           ui.Hex("#BC92FF"),
		VioletSoft:       ui.RGBA(188, 146, 255, 0.16),
		CodeBg:           ui.Hex("#16181D"),
		CodeBorder:       ui.Hex("#2C2F37"),
		UserBubbleBg:     ui.Hex("#23262E"),
		UserBubbleBorder: ui.Hex("#353944"),
		QuoteBg:          ui.Hex("#1C2230"),
		QuoteBar:         ui.Hex("#60A5FA"),
		LCDBg:            ui.Hex("#0B0C0F"),
		LCDInk:           ui.Hex("#E7ECF4"),
		LCDMuted:         ui.Hex("#8E96A8"),
		SubmitBg:         ui.Hex("#EC753D"),
		SubmitDisabled:   ui.Hex("#282B33"),
		SubmitInk:        ui.Hex("#FFFFFF"),
		OverlayBackdrop:  ui.RGBA(6, 7, 9, 0.82),
		ToastBg:          ui.Hex("#262930"),
		ToastInk:         ui.Hex("#ECEBE6"),
	}
}

// For returns the Braun ET66 palette for the requested appearance mode.
func For(dark bool) Palette {
	if dark {
		return Dark()
	}
	return Light()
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
	base.Text = p.Ink
	base.TextMuted = p.Muted
	base.Accent = p.Orange
	base.AccentHover = p.Orange
	base.AccentPressed = p.Orange
	base.AccentText = ui.Hex("#FFFFFF")
	base.Focus = p.Orange
	base.Danger = p.Red
	base.Warning = p.Amber
	base.Success = p.Emerald
	base.Inverse = p.ToastBg
	base.InverseText = p.ToastInk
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
func EffortColor(effort string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		return ui.Hex("#93C5FD")
	case "medium":
		return ui.Hex("#60A5FA")
	case "high":
		return ui.Hex("#3B82F6")
	case "xhigh":
		return ui.Hex("#0066CC")
	case "max":
		return ui.Hex("#1E40AF")
	default:
		return ui.Hex("#3B82F6")
	}
}

// ProjectTintColor returns the tint color for a project folder appearance color.
// Returns a zero ui.Color if colorName is empty or unknown.
func ProjectTintColor(colorName string, dark bool) ui.Color {
	k := strings.ToLower(strings.TrimSpace(colorName))
	switch k {
	case "red":
		return ui.Hex("#E11D48")
	case "orange":
		return ui.Hex("#EA580C")
	case "amber":
		if dark {
			return ui.Hex("#FBBF24")
		}
		return ui.Hex("#D97706")
	case "yellow":
		return ui.Hex("#CA8A04")
	case "lime":
		return ui.Hex("#65A30D")
	case "green":
		return ui.Hex("#16A34A")
	case "emerald":
		if dark {
			return ui.Hex("#34D399")
		}
		return ui.Hex("#059669")
	case "teal":
		return ui.Hex("#0D9488")
	case "cyan":
		return ui.Hex("#0891B2")
	case "sky":
		if dark {
			return ui.Hex("#60A5FA")
		}
		return ui.Hex("#0284C7")
	case "blue":
		if dark {
			return ui.Hex("#60A5FA")
		}
		return ui.Hex("#2563EB")
	case "indigo":
		return ui.Hex("#4F46E5")
	case "violet":
		if dark {
			return ui.Hex("#A78BFA")
		}
		return ui.Hex("#7C3AED")
	case "purple":
		return ui.Hex("#9333EA")
	case "fuchsia":
		return ui.Hex("#C026D3")
	case "pink":
		return ui.Hex("#DB2777")
	case "rose":
		if dark {
			return ui.Hex("#FB7185")
		}
		return ui.Hex("#F43F5E")
	case "slate", "gray":
		if dark {
			return ui.Hex("#94A3B8")
		}
		return ui.Hex("#64748B")
	case "zinc":
		if dark {
			return ui.Hex("#A1A1AA")
		}
		return ui.Hex("#71717A")
	case "coral":
		return ui.Hex("#F9735B")
	case "salmon":
		return ui.Hex("#F47279")
	case "terracotta":
		return ui.Hex("#C76B50")
	case "mint":
		return ui.Hex("#10B981")
	case "turquoise":
		return ui.Hex("#06B6D4")
	case "ocean":
		return ui.Hex("#0369A1")
	case "periwinkle":
		return ui.Hex("#818CF8")
	case "lavender":
		return ui.Hex("#A78BFA")
	case "grape":
		return ui.Hex("#A855F7")
	case "berry":
		return ui.Hex("#A21CAF")
	case "mulberry":
		return ui.Hex("#BE185D")
	case "graphite":
		return ui.Hex("#475569")
	default:
		if isValidHexColor(k) {
			return ui.Hex(k)
		}
		return ui.Color{}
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

// Keycap renders a tactile Braun ET66 pill button container with hover and active states.
func Keycap(c *ui.Context, p Palette, active bool, height float32, fn func()) ui.Element {
	bg := p.CardBg
	border := p.Border
	if active {
		bg = p.CardActive
		border = p.BorderStrong
	}
	el := ui.Row(c).
		Height(height).
		Padding(0, 9).
		Gap(5).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, border).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if el.Hovered() && !active {
		el.Background(p.CardHover)
	}
	el.Children(fn)
	return el
}

// StatusDot renders a solid circular status indicator of the given diameter.
func StatusDot(c *ui.Context, col ui.Color, size float32) {
	ui.Box(c).Size(size, size).Radius(size / 2).Background(col).Shrink(0)
}

// LiveSpinner renders a smooth GPU-animated activity spinner.
func LiveSpinner(c *ui.Context, p Palette, size float32) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx := r.X + r.W/2
		cy := r.Y + r.H/2
		rad := min(r.W, r.H)/2 - 1.5
		if rad <= 0 {
			return
		}
		painter.Stroke(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, p.BlueSoft, rad, 1.8)
		angle := float64(painter.Now().UnixMilli()%900) / 900.0 * 2 * math.Pi
		dx := float32(math.Cos(angle)) * (rad - 0.5)
		dy := float32(math.Sin(angle)) * (rad - 0.5)
		dotR := float32(2.2)
		painter.Fill(ui.Rect{X: cx + dx - dotR, Y: cy + dy - dotR, W: dotR * 2, H: dotR * 2}, p.Blue, dotR)
		painter.AnimationFrameRate(24)
	})
}
