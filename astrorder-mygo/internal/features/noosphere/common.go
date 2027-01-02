package noosphere

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func nooGold(p theme.Palette) style.Color {
	if p.Dark {
		return style.Hex("#D4A843")
	}
	return style.Hex("#B8860B")
}

func nooGoldSoft(p theme.Palette) style.Color {
	if p.Dark {
		return style.RGBA(212, 168, 67, 0.14)
	}
	return style.RGBA(184, 134, 11, 0.10)
}

func braunNoosphereCrest(p theme.Palette, size float32) {
	if size <= 0 {
		size = 24
	}
	gold := nooGold(p)
	ink := p.Ink
	ui.Box().
		Style(style.Width(size), style.Height(size), style.NoShrink(true)).
		Draw(func(pt *ui.Painter, bounds ui.Rect) {
			cx := bounds.X + bounds.W*0.5
			cy := bounds.Y + bounds.H*0.5
			scale := size / 24.0
			r1 := 10 * scale
			r2 := 5.5 * scale
			r3 := 1.8 * scale
			pt.Border(ui.Rect{X: cx - r1, Y: cy - r1, W: r1 * 2, H: r1 * 2}, ink, 1.25, r1)
			pt.Border(ui.Rect{X: cx - r2, Y: cy - r2, W: r2 * 2, H: r2 * 2}, gold, 1.25, r2)
			pt.Fill(ui.Rect{X: cx - r3, Y: cy - r3, W: r3 * 2, H: r3 * 2}, ink, r3)
		})
}

func braunEditorialScroll(p theme.Palette, key string, maxW float32, fn func()) {
	if maxW <= 0 {
		maxW = 1180
	}
	ui.ScrollView().Key(key).
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			ui.Column().
				Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(18, 26, 36, 26)).
				Children(func() {
					ui.Column().
						Style(style.Width(style.Fill), style.MaxWidth(maxW), style.Gap(16)).
						Children(fn)
				})
		})
}

type segTabItem struct {
	ID    string
	Label string
	Count int
	Tone  string // "" | "amber" | "red"
}

func braunSegmentedTabs(p theme.Palette, keyPrefix string, items []segTabItem, activeID string, onSelect func(string)) {
	ui.Row().
		Style(style.Gap(4), style.Padding(3, 3), style.Radius(10), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.NoShrink(true)).
		Children(func() {
			for _, it := range items {
				it := it
				active := it.ID == activeID
				fg := p.Muted
				weight := 500
				btnAttrs := []style.Attr{
					style.Height(30),
					style.Padding(0, 12),
					style.Gap(6),
					style.Radius(7),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				}
				if active {
					btnAttrs = append(btnAttrs, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong))
					fg = p.Ink
					weight = 640
				} else {
					btnAttrs = append(btnAttrs, style.Hover(style.Background(p.CardHover)))
				}
				btn := ui.ButtonBase().Key(keyPrefix + "-" + it.ID).
					Style(btnAttrs...).Role(ui.RoleTab).
					Label(it.Label)

				btn.Children(func() {
					ui.Text(it.Label).Style(style.FontSize(12), style.FontWeight(style.Weight(weight)), style.TextColor(fg), style.SingleLine(true))
					if it.Count > 0 {
						bFg := p.Muted
						bBg := p.WellBg
						if active {
							bFg = p.Orange
							bBg = p.OrangeSoft
						}
						if it.Tone == "amber" {
							bFg = p.Amber
							bBg = p.AmberSoft
						} else if it.Tone == "red" {
							bFg = p.Red
							bBg = p.RedSoft
						}
						ui.Box().
							Style(style.Padding(1, 6), style.Radius(99), style.Background(bBg)).
							Children(func() {
								ui.Textf("%d", it.Count).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(bFg), style.SingleLine(true))
							})
					}
				})
				btn.OnClick(func() {
					if onSelect != nil {
						onSelect(it.ID)
					}
				})
			}
		})
}

func copyWithToast(store *state.Store, text, label string) {
	copyWithToastCtx(ui.Current(), store, text, label)
}

func copyWithToastCtx(c *ui.Context, store *state.Store, text, label string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if c != nil {
		c.Post(func() {
			c.WriteClipboard(text)
		})
	}
	if store != nil {
		msg := "已复制到剪贴板"
		if label != "" {
			msg = "已复制" + label
		}
		store.PushToast(msg, state.ToastSuccess, 2*time.Second)
	}
}

var (
	// aiLongTimeout gives long-running AI operations (Council, Mirror, Ghostwrite,
	// Assimilate, Dreamer, Briefing, Self think/sleep) >= 120s headroom matching backend limits.
	aiLongTimeout = 120 * time.Second
	// overviewLoadTimeout bounds the concurrent overview + companion RPC batch.
	overviewLoadTimeout = 30 * time.Second
)

func apiCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

func aiLongCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), aiLongTimeout)
}

func overviewCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), overviewLoadTimeout)
}

func canFetchClient(client *api.Client) bool {
	if client == nil {
		return false
	}
	base, _ := client.Endpoint()
	return base != "" || runtime.GOOS == "js"
}

func popoverMenuOpts(p theme.Palette) ui.PopoverMenuButtonOptions {
	shadow := style.RGBA(18, 19, 24, 0.16)
	if p.Dark {
		shadow = style.RGBA(0, 0, 0, 0.52)
	}
	return ui.PopoverMenuButtonOptions{
		Panel: style.Of(
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Radius(10),
			style.Padding(4),
			style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -4, Color: shadow}),
		),
		Item: style.Of(
			style.Padding(6, 10),
			style.Radius(6),
			style.FontSize(12.5),
		),
	}
}

func braunCard(p theme.Palette, key string, fn func()) ui.Element {
	el := ui.Column()
	if key != "" {
		el.Key(key)
	}
	el.Style(
		style.Width(style.Fill),
		style.Radius(12),
		style.Background(p.CardBg),
		style.BorderWidth(1),
		style.BorderColor(p.Border),
		style.Padding(14, 16),
		style.Gap(10),
	).Children(fn)
	return el
}

func braunSubCard(p theme.Palette, key string, fn func()) ui.Element {
	el := ui.Column()
	if key != "" {
		el.Key(key)
	}
	el.Style(
		style.Width(style.Fill),
		style.Radius(9),
		style.Background(p.CardActive),
		style.BorderWidth(1),
		style.BorderColor(p.Border),
		style.Padding(10, 12),
		style.Gap(6),
	).Children(fn)
	return el
}

func braunAccentCard(p theme.Palette, key string, accent style.Color, fn func()) ui.Element {
	el := ui.Column()
	if key != "" {
		el.Key(key)
	}
	el.Style(
		style.Width(style.Fill),
		style.Radius(10),
		style.Background(p.CardActive),
		style.BorderWidth(1),
		style.BorderColor(p.Border),
		style.Padding(11, 13, 11, 16),
		style.Gap(7),
	).Children(func() {
		if accent.IsSet() && accent.A > 0 {
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(8), style.Bottom(8), style.Width(3), style.Background(accent), style.Radius(0, 3, 3, 0))
		}
		fn()
	})
	return el
}

func braunSkeuoSectionHeader(p theme.Palette, skeuoName, fallbackSVG, title, subtitle string, rightFn func()) {
	ui.Row().
		Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(9)).
		Children(func() {
			if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
				ui.Box().
					Style(style.Width(26), style.Height(26), style.Radius(7), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
					Children(func() {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18))
					})
			} else if fallbackSVG != "" {
				if ic := theme.Icon(fallbackSVG); ic != nil {
					ui.Icon(ic).Style(style.FontSize(15), style.TextColor(p.Orange), style.NoShrink(true))
				}
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1.5)).Children(func() {
				ui.Text(title).Style(style.FontSize(14), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
				if subtitle != "" {
					ui.Text(subtitle).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
			if rightFn != nil {
				rightFn()
			}
		})
}

func braunProgressBar(p theme.Palette, pct float64, accent style.Color, height float32) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if height <= 0 {
		height = 5
	}
	ui.Box().
		Style(style.Width(style.Fill), style.Height(height), style.Radius(height/2), style.Background(p.WellBg)).
		Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			rad := r.H / 2
			painter.Fill(r, p.WellBg, rad)
			fw := r.W * float32(pct/100.0)
			if fw > 0 {
				if fw < r.H {
					fw = r.H
				}
				painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: fw, H: r.H}, accent, rad)
			}
		})
}

// braunSyncGauge draws a precision Dieter Rams / Braun circular calibration dial
// matching PulseSpace.tsx's hero synchronization dial.
func braunSyncGauge(p theme.Palette, pct float64, size float32) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if size <= 0 {
		size = 92
	}
	ui.Box().
		Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).
		Draw(func(painter *ui.Painter, r ui.Rect) {
			cx := r.X + r.W*0.5
			cy := r.Y + r.H*0.5
			outerR := float32(math.Min(float64(r.W), float64(r.H)))*0.5 - 3
			trackR := outerR - 6

			// Subtle outer metallic bezel
			bezelCol := p.Border
			if p.Dark {
				bezelCol = style.RGBA(255, 255, 255, 0.12)
			}
			painter.Border(ui.Rect{X: cx - outerR, Y: cy - outerR, W: outerR * 2, H: outerR * 2}, bezelCol, 1, outerR)

			// 24 precision Braun dial ticks
			tickCol := p.Subtle.Alpha(0.35)
			for i := 0; i < 24; i++ {
				ang := float64(i)/24.0*math.Pi*2 - math.Pi/2
				tIn := outerR - 3.2
				if i%6 == 0 {
					tIn = outerR - 4.8
				}
				x0 := cx + float32(math.Cos(ang))*tIn
				y0 := cy + float32(math.Sin(ang))*tIn
				x1 := cx + float32(math.Cos(ang))*(outerR-0.6)
				y1 := cy + float32(math.Sin(ang))*(outerR-0.6)
				painter.Line(x0, y0, x1, y1, 1, tickCol)
			}

			// Background track ring
			trackCol := p.WellBg
			if p.Dark {
				trackCol = style.RGBA(255, 255, 255, 0.10)
			}
			painter.Border(ui.Rect{X: cx - trackR, Y: cy - trackR, W: trackR * 2, H: trackR * 2}, trackCol, 5.5, trackR)

			// Active progress arc (start at 12 o'clock)
			if pct > 0.5 {
				segs := max(8, int(pct*0.64))
				sweep := (pct / 100.0) * math.Pi * 2
				var arc ui.Path
				for i := 0; i <= segs; i++ {
					ang := -math.Pi/2 + sweep*float64(i)/float64(segs)
					px := cx + float32(math.Cos(ang))*trackR
					py := cy + float32(math.Sin(ang))*trackR
					if i == 0 {
						arc.MoveTo(px, py)
					} else {
						arc.LineTo(px, py)
					}
				}
				arcCol := p.Orange
				if pct >= 85 {
					arcCol = p.Emerald
				} else if pct >= 60 {
					arcCol = p.Orange
				} else {
					arcCol = p.Amber
				}
				painter.StrokePath(&arc, 5.5, arcCol)

				// Crisp end pip
				endAng := -math.Pi/2 + sweep
				ex := cx + float32(math.Cos(endAng))*trackR
				ey := cy + float32(math.Sin(endAng))*trackR
				painter.Fill(ui.Rect{X: ex - 3.2, Y: ey - 3.2, W: 6.4, H: 6.4}, arcCol, 3.2)
			}
		}).
		Children(func() {
			ui.Column().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(0)).Children(func() {
				ui.Textf("%.0f%%", pct).Style(style.Font("monospace"), style.FontSize(17), style.FontWeight(750), style.TextColor(p.Ink), style.SingleLine(true))
				ui.Text("同步度").Style(style.FontSize(9.5), style.FontWeight(550), style.TextColor(p.Subtle), style.SingleLine(true))
			})
		})
}

// braunMiniConfidenceRing draws a compact Braun confidence dial (matching CodexChronicleSpace.tsx).
func braunMiniConfidenceRing(p theme.Palette, pct float64, accent style.Color) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Box().Style(style.Width(18), style.Height(18), style.NoShrink(true)).Draw(func(painter *ui.Painter, r ui.Rect) {
			cx := r.X + r.W*0.5
			cy := r.Y + r.H*0.5
			rad := float32(6.8)
			bgCol := p.WellBg
			if p.Dark {
				bgCol = style.RGBA(255, 255, 255, 0.12)
			}
			painter.Border(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, bgCol, 2.4, rad)
			if pct > 1 {
				segs := 20
				sweep := (pct / 100.0) * math.Pi * 2
				var arc ui.Path
				for i := 0; i <= segs; i++ {
					ang := -math.Pi/2 + sweep*float64(i)/float64(segs)
					px := cx + float32(math.Cos(ang))*rad
					py := cy + float32(math.Sin(ang))*rad
					if i == 0 {
						arc.MoveTo(px, py)
					} else {
						arc.LineTo(px, py)
					}
				}
				painter.StrokePath(&arc, 2.4, accent)
			}
		})
		ui.Textf("置信 %.0f%%", pct).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
	})
}

// braunTwinSigil draws the astronomical concentric gold TwinSigil matching Mindstream.tsx.
func braunTwinSigil(p theme.Palette, size float32) {
	if size <= 0 {
		size = 64
	}
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true)).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx := r.X + r.W*0.5
		cy := r.Y + r.H*0.5
		r1 := r.W * 0.44
		r2 := r.W * 0.30
		r3 := r.W * 0.14
		gold := style.Hex("#B8860B")
		goldSoft := style.RGBA(184, 134, 11, 0.14)
		if p.Dark {
			gold = style.Hex("#EAB308")
			goldSoft = style.RGBA(234, 179, 8, 0.16)
		}
		painter.Fill(ui.Rect{X: cx - r1, Y: cy - r1, W: r1 * 2, H: r1 * 2}, goldSoft, r1)
		painter.Border(ui.Rect{X: cx - r1, Y: cy - r1, W: r1 * 2, H: r1 * 2}, gold.Alpha(0.35), 1.1, r1)
		painter.Border(ui.Rect{X: cx - r2, Y: cy - r2, W: r2 * 2, H: r2 * 2}, gold.Alpha(0.55), 1.2, r2)
		painter.Line(cx-r1-3, cy, cx+r1+3, cy, 0.8, gold.Alpha(0.28))
		painter.Line(cx, cy-r1-3, cx, cy+r1+3, 0.8, gold.Alpha(0.28))
		painter.Fill(ui.Rect{X: cx - r3, Y: cy - r3, W: r3 * 2, H: r3 * 2}, gold, r3)
		// Orbital satellites
		sx := cx + float32(math.Cos(-math.Pi/4))*r2
		sy := cy + float32(math.Sin(-math.Pi/4))*r2
		painter.Fill(ui.Rect{X: sx - 2.6, Y: sy - 2.6, W: 5.2, H: 5.2}, p.Orange, 2.6)
	})
}

func normalizeSyncPct(raw float64) float64 {
	if raw <= 0 {
		return 0
	}
	if raw <= 1.0 {
		raw *= 100
	}
	if raw > 100 {
		return 100
	}
	return raw
}

func realmAccentColor(p theme.Palette, rm api.NoosphereRealm, idx int) style.Color {
	if raw := strings.TrimSpace(rm.Accent); strings.HasPrefix(raw, "#") && (len(raw) == 7 || len(raw) == 4) {
		return style.Hex(raw)
	}
	palette := []style.Color{p.Blue, p.Emerald, p.Amber, p.Violet, p.Orange}
	return palette[idx%len(palette)]
}

func realmDisplayName(realms []api.NoosphereRealm, realmID string) string {
	id := strings.TrimSpace(realmID)
	if id == "" {
		return ""
	}
	for _, rm := range realms {
		if rm.ID == id || strings.EqualFold(rm.Slug, id) {
			if name := strings.TrimSpace(rm.Name); name != "" {
				return name
			}
		}
	}
	switch strings.ToLower(id) {
	case "work":
		return "工作域"
	case "life":
		return "生活域"
	case "invest", "investment", "personal_invest":
		return "个人投资域"
	default:
		return id
	}
}

func selfMessageOriginLabel(origin string) string {
	switch strings.ToLower(strings.TrimSpace(origin)) {
	case "dream", "dreaming":
		return "梦境整理"
	case "reflection", "self":
		return "分身自省"
	case "radar", "schedule":
		return "日程雷达"
	case "council":
		return "思维议会"
	case "preflight":
		return "预审提醒"
	case "briefing":
		return "战前简报"
	default:
		return origin
	}
}

func proposalKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "project_link", "project":
		return "项目归属"
	case "relation", "new_relation":
		return "新关联"
	case "principle", "principle_reinforce", "rule":
		return "原则强化"
	case "memory", "memory_capture":
		return "记忆沉淀"
	case "entity", "new_entity":
		return "新实体"
	case "insight":
		return "认知洞察"
	case "decision":
		return "决策提案"
	case "boundary", "redline":
		return "边界校准"
	default:
		if kind != "" {
			return kind
		}
		return "同化提案"
	}
}

func formatRecurrenceLabel(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case s == "":
		return ""
	case s == "daily" || s == "every_day":
		return "每天"
	case s == "weekdays" || s == "workdays":
		return "工作日"
	case s == "weekly":
		return "每周"
	case s == "monthly":
		return "每月"
	case strings.HasPrefix(s, "weekly:"):
		day := strings.TrimPrefix(s, "weekly:")
		dayMap := map[string]string{"mon": "周一", "tue": "周二", "wed": "周三", "thu": "周四", "fri": "周五", "sat": "周六", "sun": "周日"}
		if cn, ok := dayMap[day]; ok {
			return "每" + cn
		}
		return "每周"
	default:
		return raw
	}
}

func isOverdueDate(dateStr string, now time.Time) bool {
	s := strings.TrimSpace(dateStr)
	if len(s) < 10 {
		return false
	}
	parsed, err := time.ParseInLocation("2006-01-02", s[:10], time.Local)
	if err != nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	return parsed.Before(today)
}

func isTodayDate(dateStr string, now time.Time) bool {
	s := strings.TrimSpace(dateStr)
	if len(s) < 10 {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	return s[:10] == now.Format("2006-01-02")
}

func braunSectionHeader(p theme.Palette, iconName, title, subtitle string, rightFn func()) {
	ui.Row().
		Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).
		Children(func() {
			if iconName != "" {
				if ic := theme.Icon(iconName); ic != nil {
					ui.Icon(ic).Style(style.FontSize(15), style.TextColor(p.Orange), style.NoShrink(true))
				}
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(title).Style(style.FontSize(14), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
				if subtitle != "" {
					ui.Text(subtitle).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
			if rightFn != nil {
				rightFn()
			}
		})
}

func braunBadge(label string, fg, bg style.Color) {
	ui.Box().
		Style(style.Padding(2, 7), style.Radius(99), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(10.5), style.FontWeight(620), style.TextColor(fg), style.SingleLine(true))
		})
}

func braunTag(label string, fg, bg style.Color) {
	braunBadge(label, fg, bg)
}

func braunMonoBadge(label string, fg, bg style.Color) {
	ui.Box().
		Style(style.Padding(2, 7), style.Radius(6), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			ui.Text(label).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(620), style.TextColor(fg), style.SingleLine(true))
		})
}

type btnTone uint8

const (
	toneNeutral btnTone = iota
	tonePrimary
	toneAccentSoft
	toneSuccess
	toneDanger
	toneViolet
	toneGhost
)

func braunBtn(p theme.Palette, key, iconName, label string, tone btnTone, height float32) ui.Element {
	if height <= 0 {
		height = 28
	}
	var bg, border, fg style.Color
	hasBorder := true
	switch tone {
	case tonePrimary:
		bg = p.Orange
		fg = p.SubmitInk
		hasBorder = false
	case toneAccentSoft:
		bg = p.OrangeSoft
		border = p.Orange
		fg = p.Orange
	case toneSuccess:
		bg = p.EmeraldSoft
		border = p.Emerald
		fg = p.Emerald
	case toneDanger:
		bg = p.RedSoft
		border = p.Red
		fg = p.Red
	case toneViolet:
		bg = p.VioletSoft
		border = p.Violet
		fg = p.Violet
	case toneGhost:
		bg = style.Transparent
		fg = p.Muted
		hasBorder = false
	default:
		bg = p.CardBg
		border = p.Border
		fg = p.Ink
	}

	attrs := []style.Attr{
		style.Height(height),
		style.Padding(0, 10),
		style.Gap(5),
		style.Radius(7),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if bg.IsSet() && bg.A > 0 {
		attrs = append(attrs, style.Background(bg))
	}
	if hasBorder {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(border))
	}
	switch tone {
	case tonePrimary:
		attrs = append(attrs, style.Hover(style.Background(p.Orange.Alpha(0.9))), style.Pressed(style.Opacity(0.86)))
	case toneNeutral:
		attrs = append(attrs, style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)), style.Pressed(style.Background(p.CardActive)))
	case toneGhost:
		attrs = append(attrs, style.Hover(style.Background(p.CardHover)), style.Pressed(style.Background(p.CardActive)))
	default:
		attrs = append(attrs, style.Hover(style.Background(bg.Alpha(0.92))), style.Pressed(style.Opacity(0.88)))
	}

	btn := ui.ButtonBase()
	if key != "" {
		btn.Key(key)
	}
	btn.Style(attrs...).Role(ui.RoleButton).Label(label)
	btn.Children(func() {
		if iconName != "" {
			if ic := theme.Icon(iconName); ic != nil {
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(fg), style.NoShrink(true))
			}
		}
		if label != "" {
			weight := 550
			if tone == tonePrimary || tone == toneAccentSoft {
				weight = 620
			}
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Weight(weight)), style.TextColor(fg), style.SingleLine(true))
		}
	})
	return btn
}

func braunFilterPillCount(p theme.Palette, key, label string, active bool, count int) ui.Element {
	txt := label
	if count > 0 {
		txt = fmt.Sprintf("%s (%d)", label, count)
	}
	return braunFilterPill(p, key, txt, active)
}

func braunFilterPill(p theme.Palette, key, label string, active bool) ui.Element {
	fg := p.Muted
	weight := 520
	attrs := []style.Attr{
		style.Height(25),
		style.Padding(0, 9),
		style.Radius(7),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if active {
		attrs = append(attrs, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong))
		fg = p.Ink
		weight = 640
	} else {
		attrs = append(attrs, style.Hover(style.Background(p.CardHover)))
	}

	btn := ui.ButtonBase()
	if key != "" {
		btn.Key(key)
	}
	btn.Style(attrs...).Role(ui.RoleTab).Label(label)
	btn.Children(func() {
		ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Weight(weight)), style.TextColor(fg), style.SingleLine(true))
	})
	return btn
}

func braunInput(p theme.Palette, key string, val *ui.Signal[string], placeholder string) *ui.TextInputElement {
	el := ui.TextInput(val).Placeholder(placeholder)
	if key != "" {
		el.Key(key)
	}
	el.Style(
		style.PlaceholderColor(p.Subtle),
		style.Height(32),
		style.Padding(0, 10),
		style.Radius(8),
		style.Background(p.WellBg),
		style.BorderWidth(1),
		style.BorderColor(p.Border),
		style.FontSize(12.5),
		style.TextColor(p.Ink),
		style.Focused(style.BorderColor(p.Orange)),
	).Label(placeholder)
	return el
}

func braunTextArea(p theme.Palette, key string, val *ui.Signal[string], placeholder string, height float32) *ui.TextAreaElement {
	if height <= 0 {
		height = 68
	}
	el := ui.TextArea(val).Placeholder(placeholder)
	if key != "" {
		el.Key(key)
	}
	el.Style(
		style.PlaceholderColor(p.Subtle),
		style.Width(style.Fill),
		style.Height(height),
		style.Padding(8, 10),
		style.Radius(8),
		style.Background(p.WellBg),
		style.BorderWidth(1),
		style.BorderColor(p.Border),
		style.FontSize(12.5),
		style.TextColor(p.Ink),
		style.Focused(style.BorderColor(p.Orange)),
	).Label(placeholder)
	return el
}

func braunEmpty(p theme.Palette, iconName, title, subtitle string) {
	ui.Column().
		Style(style.Width(style.Fill), style.Padding(22, 16), style.Gap(6), style.Align(style.Center), style.Justify(style.Center), style.Radius(10), style.Background(p.WellBg.Alpha(0.55)), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			if iconName != "" {
				if ic := theme.Icon(iconName); ic != nil {
					ui.Icon(ic).Style(style.FontSize(22), style.TextColor(p.Subtle))
				}
			}
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Muted))
			if subtitle != "" {
				ui.Text(subtitle).Style(style.FontSize(11.5), style.TextColor(p.Subtle))
			}
		})
}

func formatCompactTime(ts string) string {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, ts); err == nil {
			if layout == "2006-01-02" {
				return parsed.Format("01-02")
			}
			return parsed.Local().Format("01-02 15:04")
		}
	}
	if len(ts) > 16 {
		return ts[:16]
	}
	return ts
}

func formatUnixTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	if sec > 1e12 {
		sec = sec / 1000
	}
	return time.Unix(sec, 0).Local().Format("01-02 15:04")
}

func parseScopeSessionKey(raw string) (agentID, sessionID string, ok bool) {
	raw = strings.TrimSpace(raw)
	idx := strings.Index(raw, "::")
	if idx <= 0 || idx+2 >= len(raw) {
		return "", "", false
	}
	return raw[:idx], raw[idx+2:], true
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "…"
}

func entityKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "person":
		return "人物"
	case "org":
		return "组织"
	case "project":
		return "项目"
	case "system":
		return "系统"
	case "asset":
		return "资产"
	case "goal":
		return "目标"
	case "place":
		return "场所"
	case "habit":
		return "节律"
	case "concept":
		return "概念"
	default:
		if kind != "" {
			return kind
		}
		return "节点"
	}
}

func principleCategoryLabel(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "redline":
		return "红线"
	case "heuristic":
		return "启发式"
	case "boundary":
		return "边界"
	case "voice":
		return "语态"
	case "value":
		return "价值观"
	default:
		if cat != "" {
			return cat
		}
		return "原则"
	}
}

func principleCategoryMeta(p theme.Palette, cat string) (label string, fg, bg style.Color) {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "redline":
		return "红线 · 硬底线", p.Red, p.RedSoft
	case "heuristic":
		return "启发式 · 权衡准则", p.Blue, p.BlueSoft
	case "boundary":
		return "边界 · 职责边界", p.Amber, p.AmberSoft
	case "voice":
		return "语态 · 表达风格", p.Violet, p.VioletSoft
	case "value":
		return "价值观 · 核心信念", p.Emerald, p.EmeraldSoft
	default:
		return principleCategoryLabel(cat), p.Muted, p.WellBg
	}
}

func knowledgeKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "experience":
		return "排障经验"
	case "pattern":
		return "复用模式"
	case "guide":
		return "操作指南"
	case "project_rule":
		return "项目规范"
	case "reference":
		return "技术参考"
	case "sop":
		return "SOP 规范"
	case "fact":
		return "事实沉淀"
	default:
		if kind != "" {
			return kind
		}
		return "经验"
	}
}

func knowledgeSummaryText(k api.NoosphereKnowledgeItem) string {
	if s := strings.TrimSpace(k.L0Summary); s != "" {
		return s
	}
	if s := strings.TrimSpace(k.Summary); s != "" {
		return s
	}
	if s := strings.TrimSpace(k.L1Overview); s != "" {
		return s
	}
	return strings.TrimSpace(k.Body)
}

func knowledgeBodyText(k api.NoosphereKnowledgeItem) string {
	if s := strings.TrimSpace(k.Body); s != "" {
		return s
	}
	if s := strings.TrimSpace(k.Content); s != "" {
		return s
	}
	if s := strings.TrimSpace(k.L1Overview); s != "" {
		return s
	}
	return strings.TrimSpace(k.Summary)
}

func decisionOutcomeMeta(p theme.Palette, outcome string) (label string, fg, bg style.Color) {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "accurate":
		return "已验证准确", p.Emerald, p.EmeraldSoft
	case "partial":
		return "部分偏差", p.Amber, p.AmberSoft
	case "regret":
		return "复盘反悔", p.Red, p.RedSoft
	default:
		return "待回访", p.Blue, p.BlueSoft
	}
}

func ghostwriteRoleLabel(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "leadership":
		return "上级 / 决策层"
	case "team":
		return "团队伙伴"
	case "peer":
		return "跨部门协作"
	case "vendor":
		return "合作方"
	case "familiar":
		return "熟人 / 亲友"
	default:
		return "自动识别"
	}
}

func ghostwriteChannelLabel(ch string) string {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "dingtalk":
		return "钉钉消息"
	case "email":
		return "正式邮件"
	case "meeting":
		return "会议口头发言"
	default:
		return "微信消息"
	}
}

func memoryKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "decision":
		return "决策"
	case "event":
		return "事件"
	case "insight":
		return "洞察"
	case "commitment":
		return "承诺"
	case "preference":
		return "偏好校准"
	case "milestone":
		return "里程碑"
	default:
		if kind != "" {
			return kind
		}
		return "随手记"
	}
}

func priorityLabel(prio string) string {
	switch strings.ToLower(strings.TrimSpace(prio)) {
	case "high":
		return "高"
	case "low":
		return "低"
	default:
		return "中"
	}
}

func priorityColors(p theme.Palette, prio string) (fg, bg style.Color) {
	switch strings.ToLower(strings.TrimSpace(prio)) {
	case "high":
		return p.Red, p.RedSoft
	case "low":
		return p.Muted, p.WellBg
	default:
		return p.Amber, p.AmberSoft
	}
}

func statusColors(p theme.Palette, status string) (label string, fg, bg style.Color) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "approved", "accepted", "accurate", "resolved", "active", "done", "ok", "completed":
		lbl := map[string]string{
			"approved":  "已批准",
			"accepted":  "已采纳",
			"accurate":  "准确",
			"resolved":  "已处理",
			"active":    "有效",
			"done":      "已完成",
			"ok":        "正常",
			"completed": "已完成",
		}[strings.ToLower(strings.TrimSpace(status))]
		return lbl, p.Emerald, p.EmeraldSoft
	case "rejected", "regret", "dismissed", "failed", "error":
		lbl := map[string]string{
			"rejected":  "已驳回",
			"regret":    "后悔",
			"dismissed": "已忽略",
			"failed":    "失败",
			"error":     "异常",
		}[strings.ToLower(strings.TrimSpace(status))]
		return lbl, p.Red, p.RedSoft
	case "partial", "stale", "deferred", "escalated", "dispatched":
		lbl := map[string]string{
			"partial":    "部分准确",
			"stale":      "待更新",
			"deferred":   "已暂缓",
			"escalated":  "已升级议会",
			"dispatched": "已派发",
		}[strings.ToLower(strings.TrimSpace(status))]
		return lbl, p.Amber, p.AmberSoft
	case "pending", "open", "":
		if strings.ToLower(strings.TrimSpace(status)) == "open" {
			return "待办", p.Blue, p.BlueSoft
		}
		return "待处理", p.Orange, p.OrangeSoft
	default:
		return status, p.Muted, p.WellBg
	}
}

func formatConfidencePct(c float64) string {
	if c <= 0 {
		return ""
	}
	if c <= 1 {
		c *= 100
	}
	return fmt.Sprintf("%.0f%%", c)
}
