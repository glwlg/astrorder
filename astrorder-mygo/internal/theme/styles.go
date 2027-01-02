package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Adaptive Braun ET66 Light/Dark color tokens created once at package init via
// style.LightDark. Using these colors in style attributes follows c.SetTheme(...)
// automatically at paint time with zero per-element signal bindings.
var (
	lightRef = Light()
	darkRef  = Dark()

	ColorCanvasBg   = s.Palette.Background
	ColorSidebarBg  = s.LightDark(lightRef.SidebarBg, darkRef.SidebarBg)
	ColorNavRailBg  = s.LightDark(lightRef.NavRailBg, darkRef.NavRailBg)
	ColorCardBg     = s.Palette.Surface
	ColorCardHover  = s.Palette.SurfaceHover
	ColorCardActive = s.Palette.SurfacePressed
	ColorWellBg     = s.LightDark(lightRef.WellBg, darkRef.WellBg)
	ColorSelectedBg = s.Palette.Selection

	ColorBorder       = s.Palette.Border
	ColorBorderStrong = s.Palette.BorderStrong

	ColorInk    = s.Palette.Text
	ColorMuted  = s.Palette.TextMuted
	ColorSubtle = s.LightDark(lightRef.Subtle, darkRef.Subtle)

	ColorOrange      = s.Palette.Accent
	ColorOrangeSoft  = s.Palette.Accent.Alpha(0.15)
	ColorEmerald     = s.LightDark(lightRef.Emerald, darkRef.Emerald)
	ColorEmeraldSoft = s.LightDark(lightRef.EmeraldSoft, darkRef.EmeraldSoft)
	ColorAmber       = s.LightDark(lightRef.Amber, darkRef.Amber)
	ColorAmberSoft   = s.LightDark(lightRef.AmberSoft, darkRef.AmberSoft)
	ColorRed         = s.LightDark(lightRef.Red, darkRef.Red)
	ColorRedSoft     = s.LightDark(lightRef.RedSoft, darkRef.RedSoft)
	ColorBlue        = s.LightDark(lightRef.Blue, darkRef.Blue)
	ColorBlueSoft    = s.LightDark(lightRef.BlueSoft, darkRef.BlueSoft)
	ColorViolet      = s.LightDark(lightRef.Violet, darkRef.Violet)
	ColorVioletSoft  = s.LightDark(lightRef.VioletSoft, darkRef.VioletSoft)

	ColorCodeBg           = s.LightDark(lightRef.CodeBg, darkRef.CodeBg)
	ColorCodeBorder       = s.LightDark(lightRef.CodeBorder, darkRef.CodeBorder)
	ColorUserBubbleBg     = s.LightDark(lightRef.UserBubbleBg, darkRef.UserBubbleBg)
	ColorUserBubbleBorder = s.LightDark(lightRef.UserBubbleBorder, darkRef.UserBubbleBorder)
	ColorQuoteBg          = s.LightDark(lightRef.QuoteBg, darkRef.QuoteBg)
	ColorQuoteBar         = s.LightDark(lightRef.QuoteBar, darkRef.QuoteBar)
	ColorLCDBg            = s.LightDark(lightRef.LCDBg, darkRef.LCDBg)
	ColorLCDInk           = s.LightDark(lightRef.LCDInk, darkRef.LCDInk)
	ColorLCDMuted         = s.LightDark(lightRef.LCDMuted, darkRef.LCDMuted)

	ColorSubmitBg        = s.LightDark(lightRef.SubmitBg, darkRef.SubmitBg)
	ColorSubmitDisabled  = s.LightDark(lightRef.SubmitDisabled, darkRef.SubmitDisabled)
	ColorSubmitInk       = s.LightDark(lightRef.SubmitInk, darkRef.SubmitInk)
	ColorOverlayBackdrop = s.LightDark(lightRef.OverlayBackdrop, darkRef.OverlayBackdrop)
	ColorToastBg         = s.Palette.Inverse
	ColorToastInk        = s.Palette.InverseText
)

var adaptivePalette = Palette{
	CanvasBg:         ColorCanvasBg,
	SidebarBg:        ColorSidebarBg,
	NavRailBg:        ColorNavRailBg,
	CardBg:           ColorCardBg,
	CardHover:        ColorCardHover,
	CardActive:       ColorCardActive,
	WellBg:           ColorWellBg,
	SelectedBg:       ColorSelectedBg,
	Border:           ColorBorder,
	BorderStrong:     ColorBorderStrong,
	Ink:              ColorInk,
	Muted:            ColorMuted,
	Subtle:           ColorSubtle,
	Orange:           ColorOrange,
	OrangeSoft:       ColorOrangeSoft,
	Emerald:          ColorEmerald,
	EmeraldSoft:      ColorEmeraldSoft,
	Amber:            ColorAmber,
	AmberSoft:        ColorAmberSoft,
	Red:              ColorRed,
	RedSoft:          ColorRedSoft,
	Blue:             ColorBlue,
	BlueSoft:         ColorBlueSoft,
	Violet:           ColorViolet,
	VioletSoft:       ColorVioletSoft,
	CodeBg:           ColorCodeBg,
	CodeBorder:       ColorCodeBorder,
	UserBubbleBg:     ColorUserBubbleBg,
	UserBubbleBorder: ColorUserBubbleBorder,
	QuoteBg:          ColorQuoteBg,
	QuoteBar:         ColorQuoteBar,
	LCDBg:            ColorLCDBg,
	LCDInk:           ColorLCDInk,
	LCDMuted:         ColorLCDMuted,
	SubmitBg:         ColorSubmitBg,
	SubmitDisabled:   ColorSubmitDisabled,
	SubmitInk:        ColorSubmitInk,
	OverlayBackdrop:  ColorOverlayBackdrop,
	ToastBg:          ColorToastBg,
	ToastInk:         ColorToastInk,
}

// Adaptive returns a Palette whose color fields are adaptive style.LightDark tokens.
// Styles constructed from Adaptive() automatically follow Light/Dark window theme switches
// at paint time without requiring reactive bindings.
func Adaptive() Palette {
	return adaptivePalette
}

// CurrentPalette returns the concrete Braun ET66 Palette matching ui.Current().Theme().
// When called inside a binding, memo, effect, or ui.Dynamic, it automatically tracks
// window theme changes.
func CurrentPalette() Palette {
	c := ui.Current()
	if c != nil && c.Theme() != nil {
		return For(c.Theme().Dark)
	}
	return Light()
}

type windowThemeBindKey struct {
	dark bool
	ver  uint64
}

// BindWindowTheme binds c's active MyGo *ui.Theme to darkSig and global appearance
// options (OLED pure black + accent presets) so toggling Light/Dark or appearance
// presets reactively updates every s.Palette token, s.LightDark color, and c.Theme()
// subscriber in that window. Call once near the top of a window's root view function.
func BindWindowTheme(c *ui.Context, darkSig *ui.Signal[bool]) {
	if c == nil || darkSig == nil {
		return
	}
	appVer := ui.NewSignal(currentAppearanceVersion()).OwnedWrite()
	ui.OnCleanup(subscribeAppearance(c, appVer))
	ui.Watch(func() windowThemeBindKey {
		return windowThemeBindKey{
			dark: darkSig.Get(),
			ver:  appVer.Get(),
		}
	}, func(k, _ windowThemeBindKey) {
		c.SetTheme(UITheme(k.dark))
	})
}

// Reusable MyGo 1.0 Braun ET66 style attribute bundles with declarative
// s.Hover / s.Pressed / s.Focused / s.FocusVisible / s.Disabled states.
var (
	// CardStyle is the elevated Braun ET66 card container.
	CardStyle = s.Of(
		s.Background(ColorCardBg),
		s.BorderWidth(1),
		s.BorderColor(ColorBorder),
		s.Radius(10),
	)

	// InteractiveCardStyle is a clickable Braun ET66 card with hover and press feedback.
	InteractiveCardStyle = s.Of(
		CardStyle,
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(ColorCardHover), s.BorderColor(ColorBorderStrong)),
		s.Pressed(s.Background(ColorCardActive), s.BorderColor(ColorBorderStrong)),
		s.FocusVisible(s.BorderColor(ColorOrange)),
		s.Disabled(s.Opacity(0.45)),
	)

	// KeycapStyle is the tactile Braun ET66 keycap button style.
	KeycapStyle = s.Of(
		s.Padding(0, 9),
		s.Gap(5),
		s.Align(s.Center),
		s.Radius(8),
		s.Background(ColorCardBg),
		s.BorderWidth(1),
		s.BorderColor(ColorBorder),
		s.Hover(s.Background(ColorCardHover), s.BorderColor(ColorBorderStrong)),
		s.Pressed(s.Background(ColorCardActive), s.BorderColor(ColorBorderStrong)),
		s.FocusVisible(s.BorderColor(ColorOrange)),
		s.Disabled(s.Opacity(0.45)),
		s.Cursor(s.CursorPointer),
		s.NoShrink(true),
	)

	// KeycapActiveStyle highlights an active/selected Braun ET66 keycap.
	KeycapActiveStyle = s.Of(
		KeycapStyle,
		s.Background(ColorCardActive),
		s.BorderColor(ColorBorderStrong),
		s.Hover(s.Background(ColorCardActive), s.BorderColor(ColorBorderStrong)),
	)

	// KeycapAccentStyle highlights an orange-accented Braun ET66 action pill.
	KeycapAccentStyle = s.Of(
		KeycapStyle,
		s.Background(ColorOrangeSoft),
		s.BorderColor(ColorOrange),
		s.Hover(s.Background(ColorOrangeSoft), s.BorderColor(ColorOrange)),
		s.Pressed(s.Background(ColorOrangeSoft), s.BorderColor(ColorOrange)),
	)

	// RowHoverStyle provides declarative hover/press feedback for list & menu rows.
	RowHoverStyle = s.Of(
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(ColorCardHover)),
		s.Pressed(s.Background(ColorCardActive)),
		s.FocusVisible(s.BorderWidth(1), s.BorderColor(ColorOrange)),
	)

	// PillStyle is a recessed rounded pill button with hover and press states.
	PillStyle = s.Of(
		s.Padding(0, 10),
		s.Gap(5),
		s.Align(s.Center),
		s.Radius(99),
		s.Background(ColorWellBg),
		s.BorderWidth(1),
		s.BorderColor(ColorBorder),
		s.Hover(s.Background(ColorCardHover), s.BorderColor(ColorBorderStrong)),
		s.Pressed(s.Background(ColorCardActive), s.BorderColor(ColorBorderStrong)),
		s.FocusVisible(s.BorderColor(ColorOrange)),
		s.Disabled(s.Opacity(0.45)),
		s.Cursor(s.CursorPointer),
		s.NoShrink(true),
	)

	// PillActiveStyle highlights a selected pill chip in Braun orange.
	PillActiveStyle = s.Of(
		PillStyle,
		s.Background(ColorOrangeSoft),
		s.BorderColor(ColorOrange),
		s.Hover(s.Background(ColorOrangeSoft), s.BorderColor(ColorOrange)),
		s.Pressed(s.Background(ColorOrangeSoft), s.BorderColor(ColorOrange)),
	)

	// PrimaryButtonStyle is the Braun ET66 primary CTA button style.
	PrimaryButtonStyle = s.Of(
		s.Padding(0, 12),
		s.Gap(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Radius(8),
		s.Background(ColorOrange),
		s.TextColor(ColorSubmitInk),
		s.Hover(s.Opacity(0.92)),
		s.Pressed(s.Opacity(0.84)),
		s.FocusVisible(s.BorderWidth(2), s.BorderColor(ColorInk)),
		s.Disabled(s.Opacity(0.45)),
		s.Cursor(s.CursorPointer),
		s.NoShrink(true),
	)

	// InputWellStyle is the recessed Braun ET66 text input / textarea field style.
	InputWellStyle = s.Of(
		s.Background(ColorWellBg),
		s.BorderWidth(1),
		s.BorderColor(ColorBorder),
		s.Radius(8),
		s.TextColor(ColorInk),
		s.PlaceholderColor(ColorSubtle),
		s.Focused(s.BorderColor(ColorOrange)),
	)
)

// KeycapReactive renders a MyGo 1.0 adaptive Braun ET66 keycap whose active state
// follows a style.BoolValue (bool, func() bool, *ui.Signal[bool], or *ui.Memo[bool])
// and automatically adapts to Light/Dark theme changes with hover and press feedback.
func KeycapReactive[V s.BoolValue](active V, height float32, fn func()) ui.Element {
	el := ui.Row().
		Style(
			KeycapStyle,
			s.Height(height),
			s.When(active, KeycapActiveStyle),
		)
	el.Children(fn)
	return el
}
