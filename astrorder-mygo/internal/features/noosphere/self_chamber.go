package noosphere

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- Gallery Editorial Design Tokens (1:1 noosphereSelf.css) ---

type nsPalette struct {
	canvas       s.Color
	surface      s.Color
	subtle       s.Color
	alt          s.Color
	hairline     s.Color
	hairlineSoft s.Color
	ink          s.Color
	inkBody      s.Color
	inkMuted     s.Color
	inkSoft      s.Color
	gold         s.Color
	goldInk      s.Color
	goldSoft     s.Color
	goldBorder   s.Color
	teal         s.Color
	tealSoft     s.Color
	tealBorder   s.Color
	danger       s.Color
	dangerSoft   s.Color
	dangerBorder s.Color
}

func nsTokens(dark bool) nsPalette {
	if dark {
		return nsPalette{
			canvas:       s.Hex("#0F1115"),
			surface:      s.Hex("#111317"),
			subtle:       s.Hex("#171A20"),
			alt:          s.Hex("#1B1F27"),
			hairline:     s.RGBA(255, 255, 255, 0.11),
			hairlineSoft: s.RGBA(255, 255, 255, 0.07),
			ink:          s.Hex("#F4F4F4"),
			inkBody:      s.Hex("#E4E4E7"),
			inkMuted:     s.Hex("#A1A1AA"),
			inkSoft:      s.Hex("#71717A"),
			gold:         s.Hex("#D4A843"),
			goldInk:      s.Hex("#E8C468"),
			goldSoft:     s.RGBA(212, 168, 67, 0.14),
			goldBorder:   s.RGBA(212, 168, 67, 0.34),
			teal:         s.Hex("#4ADE80"),
			tealSoft:     s.RGBA(74, 222, 128, 0.14),
			tealBorder:   s.RGBA(74, 222, 128, 0.28),
			danger:       s.Hex("#F87171"),
			dangerSoft:   s.RGBA(248, 113, 113, 0.14),
			dangerBorder: s.RGBA(248, 113, 113, 0.32),
		}
	}
	return nsPalette{
		canvas:       s.Hex("#FFFFFF"),
		surface:      s.Hex("#FFFFFF"),
		subtle:       s.Hex("#F7F7F8"),
		alt:          s.Hex("#F3F3F4"),
		hairline:     s.Hex("#E5E5E5"),
		hairlineSoft: s.Hex("#EEEEEE"),
		ink:          s.Hex("#000000"),
		inkBody:      s.Hex("#1A1A1A"),
		inkMuted:     s.Hex("#595959"),
		inkSoft:      s.Hex("#8A8A8A"),
		gold:         s.Hex("#B8860B"),
		goldInk:      s.Hex("#7B5800"),
		goldSoft:     s.RGBA(184, 134, 11, 0.08),
		goldBorder:   s.RGBA(184, 134, 11, 0.28),
		teal:         s.Hex("#17844B"),
		tealSoft:     s.RGBA(23, 132, 75, 0.09),
		tealBorder:   s.RGBA(23, 132, 75, 0.25),
		danger:       s.Hex("#BA1A1A"),
		dangerSoft:   s.RGBA(186, 26, 26, 0.07),
		dangerBorder: s.RGBA(186, 26, 26, 0.32),
	}
}

type nsBtnStyle uint8

const (
	nsBtnNeutral nsBtnStyle = iota
	nsBtnPrimary
	nsBtnGhost
	nsBtnDanger
	nsBtnActiveGold
)

func nsButton(ns nsPalette, key, iconName, label string, btnStyle nsBtnStyle, sm bool, disabled bool) ui.Element {
	h := float32(32)
	px := float32(13)
	fs := float32(12.5)
	if sm {
		h = 28
		px = 10
		fs = 12
	}
	if btnStyle == nsBtnGhost {
		px = 8
	}

	var bg, border, fg s.Color
	hasBorder := true
	weight := 520
	switch btnStyle {
	case nsBtnPrimary:
		bg = ns.ink
		border = ns.ink
		fg = ns.canvas
		weight = 580
	case nsBtnGhost:
		hasBorder = false
		fg = ns.inkMuted
		weight = 480
	case nsBtnDanger:
		border = ns.dangerBorder
		fg = ns.danger
	case nsBtnActiveGold:
		bg = ns.goldSoft
		border = ns.gold
		fg = ns.goldInk
		weight = 560
	default:
		bg = ns.canvas
		border = ns.hairline
		fg = ns.inkBody
	}

	attrs := []s.Attr{
		s.Height(h),
		s.Padding(0, px),
		s.Gap(5),
		s.Radius(4),
		s.Align(s.Center),
		s.NoShrink(true),
	}
	if bg.IsSet() && bg.A > 0 {
		attrs = append(attrs, s.Background(bg))
	}
	if hasBorder {
		attrs = append(attrs, s.BorderWidth(1), s.BorderColor(border))
	}

	var hoverFg s.Color
	if disabled {
		attrs = append(attrs, s.Opacity(0.42))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
		switch btnStyle {
		case nsBtnPrimary:
			attrs = append(attrs, s.Hover(s.Opacity(0.84)))
		case nsBtnGhost:
			attrs = append(attrs, s.Hover(s.Background(ns.subtle)))
			hoverFg = ns.ink
		case nsBtnDanger:
			attrs = append(attrs, s.Hover(s.Background(ns.danger), s.BorderColor(ns.danger)))
			hoverFg = s.Hex("#FFFFFF")
		default:
			attrs = append(attrs, s.Hover(s.Background(ns.subtle), s.BorderColor(ns.ink)))
			hoverFg = ns.ink
		}
	}

	btn := ui.ButtonBase()
	if key != "" {
		btn.Key(key)
	}
	btn.Style(attrs...).Role(ui.RoleButton).Label(label)
	if !disabled && hoverFg.IsSet() {
		btn.Group()
	}

	btn.Children(func() {
		if iconName != "" {
			if ic := theme.Icon(iconName); ic != nil {
				iconAttrs := []s.Attr{s.FontSize(13), s.TextColor(fg), s.NoShrink(true)}
				if !disabled && hoverFg.IsSet() {
					iconAttrs = append(iconAttrs, s.GroupHover(s.TextColor(hoverFg)))
				}
				ui.Icon(ic).Style(iconAttrs...)
			}
		}
		if label != "" {
			txtAttrs := []s.Attr{s.FontSize(fs), s.FontWeight(s.Weight(weight)), s.TextColor(fg), s.SingleLine(true)}
			if !disabled && hoverFg.IsSet() {
				txtAttrs = append(txtAttrs, s.GroupHover(s.TextColor(hoverFg)))
			}
			ui.Text(label).Style(txtAttrs...)
		}
	})
	return btn
}

func nsGoldLink(ns nsPalette, key, label string, withArrow bool, fontSize float32) ui.Element {
	if fontSize <= 0 {
		fontSize = 12.5
	}
	btn := ui.ButtonBase()
	if key != "" {
		btn.Key(key)
	}
	btn.Style(s.Padding(2, 2), s.Gap(4), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
		Group().
		Role(ui.RoleButton).
		Label(label)

	btn.Children(func() {
		ui.Text(label).Style(s.FontSize(fontSize), s.FontWeight(580), s.TextColor(ns.goldInk), s.GroupHover(s.TextColor(ns.gold)), s.SingleLine(true))
		if withArrow {
			if ic := theme.Icon("arrow-up-right"); ic != nil {
				ui.Icon(ic).Style(s.FontSize(fontSize), s.TextColor(ns.goldInk), s.GroupHover(s.TextColor(ns.gold)), s.NoShrink(true))
			} else {
				ui.Text("↗").Style(s.FontSize(fontSize), s.TextColor(ns.goldInk), s.GroupHover(s.TextColor(ns.gold)), s.SingleLine(true))
			}
		}
	})
	return btn
}

type nsPillTone uint8

const (
	nsPillDefault nsPillTone = iota
	nsPillGold
	nsPillCobalt
	nsPillTeal
	nsPillDanger
)

func nsPill(ns nsPalette, text string, tone nsPillTone, mono bool) {
	bg := ns.subtle
	border := ns.hairline
	fg := ns.inkMuted
	switch tone {
	case nsPillGold:
		bg = ns.goldSoft
		border = ns.goldBorder
		fg = ns.goldInk
	case nsPillCobalt:
		bg = s.Color{}
		border = ns.hairline
		fg = ns.ink
	case nsPillTeal:
		bg = ns.tealSoft
		border = ns.tealBorder
		fg = ns.teal
	case nsPillDanger:
		bg = ns.dangerSoft
		border = ns.dangerBorder
		fg = ns.danger
	}
	boxAttrs := []s.Attr{s.Padding(2, 7), s.Radius(3), s.BorderWidth(1), s.BorderColor(border), s.NoShrink(true)}
	if bg.IsSet() && bg.A > 0 {
		boxAttrs = append(boxAttrs, s.Background(bg))
	}
	ui.Box().
		Style(boxAttrs...).
		Children(func() {
			txtAttrs := []s.Attr{s.FontSize(11), s.FontWeight(540), s.TextColor(fg), s.SingleLine(true)}
			if mono {
				txtAttrs = append(txtAttrs, s.Font("monospace"))
			}
			ui.Text(text).Style(txtAttrs...)
		})
}

func nsCallout(ns nsPalette, eyebrow, body string, teal bool) {
	ruleCol := ns.gold
	eyebrowCol := ns.goldInk
	if teal {
		ruleCol = ns.teal
		eyebrowCol = ns.teal
	}
	ui.Column().
		Style(s.Width(s.Fill), s.Padding(4, 0, 4, 14), s.BorderColor(ruleCol), s.Gap(3), s.BorderWidth(0, 0, 0, 2)).
		Children(func() {
			if eyebrow != "" {
				ui.Text(eyebrow).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(620), s.TextColor(eyebrowCol), s.SingleLine(true))
			}
			ui.Text(body).Style(s.FontSize(13), s.LineHeight(1.68), s.TextColor(ns.ink))
		})
}

func nsKVBox(ns nsPalette, text string) {
	ui.Box().
		Style(s.Width(s.Fill), s.Padding(4, 0, 4, 12), s.BorderColor(ns.hairline), s.BorderWidth(0, 0, 0, 1)).
		Children(func() {
			ui.Text(text).Style(s.FontSize(12.5), s.LineHeight(1.62), s.TextColor(ns.inkBody))
		})
}

func nsBanner(ns nsPalette, text string, kind string) {
	var bg, border, fg s.Color
	switch kind {
	case "error":
		bg, border, fg = ns.dangerSoft, ns.dangerBorder, ns.danger
	case "warn":
		bg, border, fg = ns.goldSoft, ns.goldBorder, ns.ink
	default:
		bg, border, fg = ns.tealSoft, ns.tealBorder, ns.ink
	}
	ui.Box().
		Style(s.Width(s.Fill), s.Padding(9, 13), s.Radius(4), s.Background(bg), s.BorderWidth(1), s.BorderColor(border)).
		Children(func() {
			ui.Text(text).Style(s.FontSize(12.5), s.LineHeight(1.55), s.TextColor(fg))
		})
}

func nsSwitchRow(ns nsPalette, key, label, desc string, checked, disabled, topBorder bool, onToggle func(bool)) {
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(12, 4), s.Gap(16), s.Align(s.Start)}
	if topBorder {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(ns.hairlineSoft))
	}
	if disabled {
		attrs = append(attrs, s.Opacity(0.46))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer), s.Hover(s.Background(ns.subtle)))
	}
	btn := ui.ButtonBase().Key(key).
		Style(attrs...).
		Role(ui.RoleSwitch).
		Label(label)
	btn.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(label).Style(s.FontSize(13), s.FontWeight(560), s.TextColor(ns.ink), s.LineHeight(1.45))
			if desc != "" {
				ui.Text(desc).Style(s.FontSize(12), s.TextColor(ns.inkMuted), s.LineHeight(1.5))
			}
		})
		trackBg := ns.hairline
		knobX := float32(2)
		if checked {
			trackBg = ns.ink
			knobX = 17
		}
		knobCol := ns.canvas
		if !checked {
			knobCol = s.Hex("#FFFFFF")
		}
		ui.Box().
			Style(s.Width(34), s.Height(19), s.Margin(2, 0, 0, 0), s.Radius(10), s.Background(trackBg), s.NoShrink(true)).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(r, trackBg, r.H/2)
				pt.Fill(ui.Rect{X: r.X + knobX, Y: r.Y + 2, W: 15, H: 15}, knobCol, 7.5)
			})
	})
	if !disabled && onToggle != nil {
		btn.OnClick(func() {
			onToggle(!checked)
		})
	}
}

func nsInput(ns nsPalette, key string, val *ui.Signal[string], placeholder string) *ui.TextInputElement {
	el := ui.TextInput(val).Placeholder(placeholder)
	if key != "" {
		el.Key(key)
	}
	el.Style(
		s.PlaceholderColor(ns.inkSoft),
		s.Height(34),
		s.Padding(0, 11),
		s.Radius(4),
		s.Background(ns.canvas),
		s.BorderWidth(1),
		s.BorderColor(ns.hairline),
		s.FontSize(13),
		s.TextColor(ns.ink),
		s.Focused(s.BorderColor(ns.ink)),
	).Label(placeholder)
	return el
}

func nsTextArea(ns nsPalette, key string, val *ui.Signal[string], placeholder string, height float32) *ui.TextAreaElement {
	if height <= 0 {
		height = 68
	}
	el := ui.TextArea(val).Placeholder(placeholder)
	if key != "" {
		el.Key(key)
	}
	el.Style(
		s.PlaceholderColor(ns.inkSoft),
		s.Width(s.Fill),
		s.Height(height),
		s.Padding(8, 11),
		s.Radius(4),
		s.Background(ns.canvas),
		s.BorderWidth(1),
		s.BorderColor(ns.hairline),
		s.FontSize(13),
		s.TextColor(ns.ink),
		s.Focused(s.BorderColor(ns.ink)),
	).Label(placeholder)
	return el
}

func nsSelectBtn(ns nsPalette, key, ariaLabel, currentLabel string, disabled bool) ui.Element {
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(34),
		s.Padding(0, 11),
		s.Gap(8),
		s.Radius(4),
		s.Background(ns.canvas),
		s.BorderWidth(1),
		s.BorderColor(ns.hairline),
		s.Align(s.Center),
	}
	if disabled {
		attrs = append(attrs, s.Opacity(0.48))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer), s.Hover(s.BorderColor(ns.ink)))
	}
	btn := ui.ButtonBase()
	if key != "" {
		btn.Key(key)
	}
	btn.Style(attrs...).Role(ui.RoleButton).Label(ariaLabel)
	btn.Children(func() {
		ui.Text(currentLabel).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(ns.ink), s.SingleLine(true), s.Ellipsis("…"))
		if ic := theme.Icon("chevron-down"); ic != nil {
			ui.Icon(ic).Style(s.FontSize(13), s.TextColor(ns.inkSoft), s.NoShrink(true))
		}
	})
	return btn
}

// twinGoldSigil draws the 52px astronomical concentric gold emblem matching Mindstream.tsx TwinGoldSigil.
func twinGoldSigil(ns nsPalette, active bool) {
	ui.Box().Style(s.Width(52), s.Height(52), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		cx := r.X + r.W*0.5
		cy := r.Y + r.H*0.5
		pt.Border(ui.Rect{X: cx - 24, Y: cy - 24, W: 48, H: 48}, ns.hairline, 1.0, 24)
		if active {
			pt.Border(ui.Rect{X: cx - 17, Y: cy - 17, W: 34, H: 34}, ns.gold, 1.25, 17)
		} else {
			// Dashed mid-ring when inactive
			const segs = 24
			for i := 0; i < segs; i += 2 {
				a0 := float64(i) / float64(segs) * math.Pi * 2
				a1 := float64(i+1) / float64(segs) * math.Pi * 2
				pt.Line(
					cx+float32(math.Cos(a0))*17, cy+float32(math.Sin(a0))*17,
					cx+float32(math.Cos(a1))*17, cy+float32(math.Sin(a1))*17,
					1.1, ns.hairline,
				)
			}
		}
		pt.Border(ui.Rect{X: cx - 9.5, Y: cy - 9.5, W: 19, H: 19}, ns.ink.Alpha(0.22), 1.0, 9.5)
		coreCol := ns.inkSoft
		if active {
			coreCol = ns.gold
		}
		pt.Fill(ui.Rect{X: cx - 3.2, Y: cy - 3.2, W: 6.4, H: 6.4}, coreCol, 3.2)
	})
}

// --- Formatting & Deep-Copy Helpers ---

func formatSelfTokenCount(n int64) string {
	if n <= 0 {
		return "0"
	}
	if n >= 100_000_000 {
		yi := float64(n) / 100_000_000
		if yi == math.Trunc(yi) {
			return fmt.Sprintf("%.0f 亿", yi)
		}
		return fmt.Sprintf("%.1f 亿", yi)
	}
	if n >= 10_000 {
		wan := float64(n) / 10_000
		if wan >= 100 {
			return fmt.Sprintf("%.0f 万", math.Round(wan))
		}
		return strings.TrimSuffix(fmt.Sprintf("%.1f", wan), ".0") + " 万"
	}
	return strconv.FormatInt(n, 10)
}

func formatSelfDuration(start, end int64) string {
	if start <= 0 || end <= 0 || end < start {
		return ""
	}
	sec := end - start
	if sec < 1 {
		sec = 1
	}
	if sec < 60 {
		return fmt.Sprintf("%d 秒", sec)
	}
	min := sec / 60
	rem := sec % 60
	if rem > 0 {
		return fmt.Sprintf("%d 分 %d 秒", min, rem)
	}
	return fmt.Sprintf("%d 分", min)
}

func selfRunStateLabel(st string) string {
	switch st {
	case "running":
		return "思考中"
	case "completed":
		return "已完成"
	case "failed":
		return "执行失败"
	case "discarded":
		return "已跳过"
	case "cancelled":
		return "已中止"
	case "uncertain":
		return "结果未知"
	default:
		return st
	}
}

func formatSelfDateTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	if sec > 1e12 {
		sec /= 1000
	}
	return time.Unix(sec, 0).Local().Format("2006/01/02 15:04:05")
}

func formatSelfDate(sec int64) string {
	if sec <= 0 {
		return ""
	}
	if sec > 1e12 {
		sec /= 1000
	}
	return time.Unix(sec, 0).Local().Format("2006/01/02")
}

func cloneNoosphereSelf(src api.NoosphereSelf) api.NoosphereSelf {
	dst := src
	dst.RealmIDs = append([]string(nil), src.RealmIDs...)
	if src.Sources != nil {
		dst.Sources = make(map[string]string, len(src.Sources))
		for k, v := range src.Sources {
			dst.Sources[k] = v
		}
	}
	dst.Facts = append([]api.NoosphereSelfFact(nil), src.Facts...)
	dst.Signals = append([]api.NoosphereSelfSignal(nil), src.Signals...)
	dst.Books = append([]api.NoosphereSelfBook(nil), src.Books...)
	dst.AvailableAgents = append([]api.NoosphereSelfAgentOption(nil), src.AvailableAgents...)
	if src.Reflection != nil {
		cp := *src.Reflection
		dst.Reflection = &cp
	}
	if src.LongReview != nil {
		lr := *src.LongReview
		lr.Cases = append([]api.NoosphereSelfLongReviewCase(nil), src.LongReview.Cases...)
		if src.LongReview.Answer != nil {
			ans := *src.LongReview.Answer
			lr.Answer = &ans
		}
		dst.LongReview = &lr
	}
	if src.ChannelTags != nil {
		ct := api.NoosphereSelfChannelTags{
			SelfHostedModels: append([]string(nil), src.ChannelTags.SelfHostedModels...),
		}
		if src.ChannelTags.AgentMasked != nil {
			ct.AgentMasked = make(map[string]bool, len(src.ChannelTags.AgentMasked))
			for k, v := range src.ChannelTags.AgentMasked {
				ct.AgentMasked[k] = v
			}
		}
		dst.ChannelTags = &ct
	}
	if src.Activity != nil {
		act := *src.Activity
		act.DelegationRoutes = append([]api.NoosphereSelfDelegationRoute(nil), src.Activity.DelegationRoutes...)
		act.DelegatedSessions = append([]api.NoosphereSelfDelegatedSession(nil), src.Activity.DelegatedSessions...)
		act.Senses = append([]string(nil), src.Activity.Senses...)
		act.AgentRuns = append([]api.NoosphereSelfRunRecord(nil), src.Activity.AgentRuns...)
		if len(src.Activity.Topics) > 0 {
			act.Topics = make([]api.NoosphereSelfTopic, len(src.Activity.Topics))
			for i, t := range src.Activity.Topics {
				t.Deliverables = append([]api.NoosphereSelfDeliverable(nil), t.Deliverables...)
				act.Topics[i] = t
			}
		}
		if src.Activity.Sleep != nil {
			sl := *src.Activity.Sleep
			if len(src.Activity.Sleep.History) > 0 {
				sl.History = make([]api.NoosphereSelfSleepRun, len(src.Activity.Sleep.History))
				for i, r := range src.Activity.Sleep.History {
					if len(r.Changes) > 0 {
						r.Changes = make([]api.NoosphereSelfSleepChange, len(r.Changes))
						for j, ch := range src.Activity.Sleep.History[i].Changes {
							ch.AbsorbedIDs = append([]string(nil), ch.AbsorbedIDs...)
							ch.AbsorbedTitles = append([]string(nil), ch.AbsorbedTitles...)
							r.Changes[j] = ch
						}
					}
					sl.History[i] = r
				}
			}
			if len(src.Activity.Sleep.Dreams) > 0 {
				sl.Dreams = make([]api.NoosphereSelfDream, len(src.Activity.Sleep.Dreams))
				for i, d := range src.Activity.Sleep.Dreams {
					d.Seeds = append([]string(nil), d.Seeds...)
					sl.Dreams[i] = d
				}
			}
			act.Sleep = &sl
		}
		if src.Activity.Travel != nil {
			tr := *src.Activity.Travel
			tr.Postcards = append([]api.NoosphereSelfPostcard(nil), src.Activity.Travel.Postcards...)
			act.Travel = &tr
		}
		dst.Activity = &act
	}
	return dst
}

func cloneNoosphereSelfFlow(src api.NoosphereSelfFlow) api.NoosphereSelfFlow {
	dst := src
	dst.Runs = append([]api.NoosphereSelfRunRecord(nil), src.Runs...)
	if len(src.Topics) > 0 {
		dst.Topics = make([]api.NoosphereSelfFlowTopic, len(src.Topics))
		for i, t := range src.Topics {
			t.Deliverables = append([]api.NoosphereSelfDeliverable(nil), t.Deliverables...)
			dst.Topics[i] = t
		}
	}
	dst.Released = append([]api.NoosphereSelfReleasedTopic(nil), src.Released...)
	if src.LatestDream != nil {
		d := *src.LatestDream
		d.Seeds = append([]string(nil), src.LatestDream.Seeds...)
		dst.LatestDream = &d
	}
	if src.LatestPostcard != nil {
		pc := *src.LatestPostcard
		dst.LatestPostcard = &pc
	}
	return dst
}

// --- Main Entry: 分身 Space (1:1 Mindstream.tsx) ---

type twinSubTabDef struct {
	id    string
	label string
}

var twinSubTabs = []twinSubTabDef{
	{id: "flow", label: "心流与惦记"},
	{id: "life", label: "梦境与游历"},
	{id: "self", label: "自我认识"},
	{id: "study", label: "私人书房"},
	{id: "boundaries", label: "边界设置"},
}

func (p *Page) renderSelfTab(pal theme.Palette, snap pageSnapshot) {
	ns := nsTokens(snap.dark)
	if p.selfSection != "flow" && p.selfSection != "life" && p.selfSection != "self" && p.selfSection != "study" && p.selfSection != "boundaries" {
		p.selfSection = "flow"
	}

	selfData := snap.selfState
	flow := snap.selfFlow
	act := selfData.Activity

	// Background polling while digital self / travel / sleep / urgent topics are actively running.
	shouldPoll := flow.Running || flow.TravelRunning ||
		(act != nil && (act.Running || (act.Sleep != nil && act.Sleep.Running) || (act.Travel != nil && act.Travel.Running)))
	if !shouldPoll {
		for _, t := range flow.Topics {
			if t.Urgent {
				shouldPoll = true
				break
			}
		}
	}
	p.syncSelfPolling(shouldPoll, snap.activeRealmID)

	// Bucket flow topics matching Mindstream.tsx: sections[0]=recent, sections[1]=research, sections[2]=draft.
	var recentTopics, researchTopics, draftTopics []api.NoosphereSelfFlowTopic
	for _, t := range flow.Topics {
		switch {
		case strings.TrimSpace(t.Draft) != "":
			draftTopics = append(draftTopics, t)
		case t.Research:
			researchTopics = append(researchTopics, t)
		default:
			recentTopics = append(recentTopics, t)
		}
	}
	sortFlowTopics := func(list []api.NoosphereSelfFlowTopic) {
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].CheckedAt > list[j].CheckedAt
		})
	}
	sortFlowTopics(draftTopics)
	sortFlowTopics(recentTopics)
	sortFlowTopics(researchTopics)

	var leadTopic *api.NoosphereSelfFlowTopic
	switch {
	case len(draftTopics) > 0:
		leadTopic = &draftTopics[0]
	case len(recentTopics) > 0:
		leadTopic = &recentTopics[0]
	case len(researchTopics) > 0:
		leadTopic = &researchTopics[0]
	}

	isRunningNow := flow.Running || (act != nil && act.Running)
	isEnabled := flow.Enabled || (act != nil && act.Enabled)
	lastRunAt := flow.LastRun
	if lastRunAt == 0 && act != nil {
		lastRunAt = act.LastRun
	}
	lastRunStatus := strings.TrimSpace(flow.Status)
	if lastRunStatus == "" && act != nil {
		lastRunStatus = strings.TrimSpace(act.Status)
	}
	lastRunTrigger := strings.TrimSpace(flow.Trigger)
	if lastRunTrigger == "" && act != nil {
		lastRunTrigger = strings.TrimSpace(act.Trigger)
	}

	ui.ScrollView().Key("noo-twin-scroll").
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Background(ns.canvas)).
		Children(func() {
			ui.Column().
				Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(26, 36, 56, 36)).
				Children(func() {
					ui.Column().
						Style(s.Width(s.Fill), s.MaxWidth(1560), s.Gap(0)).
						Children(func() {
							// 1. Asymmetric 66/34 Editorial Spotlight Hero
							p.renderTwinHero(ns, snap, leadTopic, len(flow.Topics), len(draftTopics), len(researchTopics), isEnabled, isRunningNow)

							// 2. 5 Underline Sub-Tabs Bar + Live Flow Run Status
							p.renderTwinSubTabsBar(ns, snap, isEnabled, isRunningNow, lastRunAt, lastRunTrigger, lastRunStatus)

							// 3. Active Sub-Tab Body
							switch p.selfSection {
							case "life":
								p.renderSelfLifeSection(pal, ns, snap)
							case "self":
								p.renderSelfProfileSection(pal, ns, snap)
							case "study":
								p.renderSelfStudySection(pal, ns, snap)
							case "boundaries":
								p.renderSelfBoundariesSection(pal, ns, snap)
							default:
								p.renderSelfFlowSection(pal, ns, snap, draftTopics, recentTopics, researchTopics, isRunningNow)
							}
						})
				})
		})

	// Modal overlays rendered on top via ui.Overlay
	if p.selfInboxOpen {
		p.renderSelfInboxModal(pal, ns, snap)
	}
	if p.selfPreviewImg != nil {
		p.renderSelfImageLightbox(pal, ns, snap)
	}
}

func (p *Page) renderTwinHero(
	ns nsPalette,
	snap pageSnapshot,
	leadTopic *api.NoosphereSelfFlowTopic,
	activeCount, draftCount, researchCount int,
	isEnabled, isRunningNow bool,
) {
	act := snap.selfState.Activity
	unread := p.countUnreadSelf(snap)

	ui.Row().Key("ns-twin-hero").
		Style(s.Width(s.Fill), s.Padding(4, 0, 28, 0), s.BorderColor(ns.hairline), s.Align(s.Stretch), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Left 66%: Eyebrow + Editorial Headline + Gold-Ruled Lead Quote
			ui.Column().
				Style(s.Grow(1.9), s.MinWidth(0), s.Padding(0, 36, 0, 0), s.Gap(12)).
				Children(func() {
					ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text("数字分身").Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(560), s.TextColor(ns.goldInk), s.SingleLine(true))
						ui.Text("·").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.goldInk), s.SingleLine(true))
						scopeTxt := "统一视角"
						if snap.activeRealmID != "" {
							scopeTxt = "单域筛选"
						}
						ui.Text(scopeTxt).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(560), s.TextColor(ns.goldInk), s.SingleLine(true))
						if snap.selfLoadedFlow || snap.selfLoadedSelf {
							ui.Text("·").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.goldInk), s.SingleLine(true))
							runState := "自主思考未运行"
							if isEnabled {
								runState = "自主思考运行中"
							}
							ui.Text(runState).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(560), s.TextColor(ns.goldInk), s.SingleLine(true))
						}
						if snap.activeRealmID != "" {
							ui.Text("·").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.goldInk), s.SingleLine(true))
							clearLink := nsGoldLink(ns, "ns-hero-clear-realm", "查看全部思绪", false, 11.5)
							clearLink.OnClick(func() {
								p.selectRealm("")
							})
						}
					})

					headline := "安静思索中，等待值得留下的话题"
					if leadTopic != nil && strings.TrimSpace(leadTopic.Title) != "" {
						headline = leadTopic.Title
					}
					ui.Text(headline).
						Style(s.FontSize(26), s.FontWeight(650), s.LineHeight(1.3), s.TextColor(ns.ink))

					leadQuote := "一个完整的数字分身，跨领域持续观察、研究与惦记；所有对话仍严格回到各自的上下文。"
					if leadTopic != nil {
						switch {
						case strings.TrimSpace(leadTopic.Draft) != "":
							leadQuote = leadTopic.Draft
						case strings.TrimSpace(leadTopic.Note) != "":
							leadQuote = leadTopic.Note
						case strings.TrimSpace(leadTopic.Basis) != "":
							leadQuote = leadTopic.Basis
						}
					}
					ui.Box().
						Style(s.Width(s.Fill), s.MaxWidth(640), s.Padding(2, 0, 2, 16), s.BorderColor(ns.gold), s.BorderWidth(0, 0, 0, 2)).
						Children(func() {
							ui.Text(leadQuote).Style(s.FontSize(14), s.LineHeight(1.72), s.TextColor(ns.inkMuted))
						})
				})

			// Right 34%: Sigil + Status + Single Telemetry Line + 3 Compact Actions
			ui.Column().
				Style(s.Grow(1), s.MinWidth(290), s.Padding(0, 0, 0, 32), s.BorderColor(ns.hairline), s.Justify(s.Center), s.Gap(16), s.BorderWidth(0, 0, 0, 1)).
				Children(func() {
					ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
						twinGoldSigil(ns, isEnabled)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
							ui.Row().Style(s.Gap(7), s.Align(s.Center)).Children(func() {
								dotCol := ns.inkSoft
								if isEnabled {
									dotCol = ns.teal
								}
								ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotCol), s.NoShrink(true))
								statusLbl := "静默待命"
								if isRunningNow {
									statusLbl = "数字分身思考中…"
								} else if isEnabled {
									statusLbl = "数字分身在线"
								}
								ui.Text(statusLbl).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(ns.ink), s.SingleLine(true))
							})
							if snap.selfLoadedFlow || snap.selfLoadedSelf {
								tel := fmt.Sprintf("活跃 %d · 待聊 %d · 探索 %d", activeCount, draftCount, researchCount)
								if act != nil && act.AgentID != "" {
									budget := act.DailyTokenBudget
									if budget <= 0 {
										budget = 100_000_000
									}
									tel += fmt.Sprintf(" · 今日 Token %s / %s", formatSelfTokenCount(act.TokensUsed), formatSelfTokenCount(budget))
								}
								ui.Text(tel).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkMuted), s.LineHeight(1.45))
							}
						})
					})

					ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Wrap(true)).Children(func() {
						// SelfInbox trigger button with gold unread badge (1:1 SelfInbox placement='page')
						inboxBtn := ui.ButtonBase().Key("ns-open-self-inbox").
							Style(
								s.Height(28),
								s.Padding(0, 10),
								s.Gap(6),
								s.Radius(4),
								s.Background(ns.canvas),
								s.BorderWidth(1),
								s.BorderColor(ns.hairline),
								s.Hover(s.Background(ns.subtle), s.BorderColor(ns.ink)),
								s.Align(s.Center),
								s.Cursor(s.CursorPointer),
								s.NoShrink(true),
							).Role(ui.RoleButton).
							Label("识海消息")

						inboxBtn.Children(func() {
							if ic := theme.Icon("chat"); ic != nil {
								ui.Icon(ic).Style(s.FontSize(13.5), s.TextColor(ns.inkBody), s.NoShrink(true))
							}
							ui.Text("识海消息").Style(s.FontSize(12), s.FontWeight(540), s.TextColor(ns.inkBody), s.SingleLine(true))
							if unread > 0 {
								ui.Box().
									Style(s.Padding(1, 5), s.Radius(3), s.Background(ns.gold), s.NoShrink(true)).
									Children(func() {
										ui.Textf("%d", unread).Style(s.Font("monospace"), s.FontSize(10), s.FontWeight(650), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
									})
							}
						})
						inboxBtn.OnClick(func() {
							p.openSelfInbox("", "")
						})

						boundLink := nsGoldLink(ns, "ns-hero-boundaries", "调整边界与节律", true, 12.5)
						boundLink.OnClick(func() {
							p.selfSection = "boundaries"
							p.ensureBoundariesMetaLoaded(snap)
							p.bump()
						})

						refLbl := "刷新心流"
						if snap.loadingSelf {
							refLbl = "刷新中…"
						}
						refBtn := nsButton(ns, "ns-hero-refresh-flow", "refresh", refLbl, nsBtnGhost, true, snap.loadingSelf)
						refBtn.OnClick(func() {
							if !snap.loadingSelf {
								p.loadSelfChamber(snap.activeRealmID)
							}
						})
					})
				})
		})
}

func (p *Page) renderTwinSubTabsBar(
	ns nsPalette,
	snap pageSnapshot,
	isEnabled, isRunningNow bool,
	lastRunAt int64,
	lastRunTrigger, lastRunStatus string,
) {
	act := snap.selfState.Activity

	ui.Row().Key("ns-subtabs-bar").
		Style(s.Width(s.Fill), s.BorderColor(ns.hairline), s.Margin(0, 0, 24, 0), s.Align(s.Center), s.Gap(16), s.Wrap(true), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().Style(s.Gap(26), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				for _, tab := range twinSubTabs {
					tab := tab
					active := p.selfSection == tab.id
					btn := ui.ButtonBase().Key("ns-twin-subtab-"+tab.id).
						Style(s.Height(44), s.Padding(0, 2), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Role(ui.RoleTab).
						Label(tab.label)

					fg := ns.inkMuted
					w := 480
					if active {
						fg = ns.ink
						w = 640
					} else {
						btn.Group()
					}
					btn.Children(func() {
						txtAttrs := []s.Attr{s.FontSize(13.5), s.FontWeight(s.Weight(w)), s.TextColor(fg), s.SingleLine(true)}
						if !active {
							txtAttrs = append(txtAttrs, s.GroupHover(s.TextColor(ns.ink)))
						}
						ui.Text(tab.label).Style(txtAttrs...)
						if active {
							ui.Box().
								Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(2), s.Background(ns.ink))
						}
					})
					btn.OnClick(func() {
						p.selfSection = tab.id
						p.bump()
					})
				}
			})

			ui.Box().Style(s.Grow(1))

			if p.selfSection == "flow" && (snap.selfLoadedFlow || snap.selfLoadedSelf) {
				var statusCaption string
				switch {
				case isRunningNow:
					trig := lastRunTrigger
					if trig == "" {
						trig = "推进中"
					}
					statusCaption = fmt.Sprintf("正在思考（%s）…", trig)
				case lastRunAt > 0 && lastRunStatus != "":
					statusCaption = fmt.Sprintf("最近执行 %s · %s", formatSelfDateTime(lastRunAt), lastRunStatus)
				case isEnabled:
					if act != nil && act.AgentID != "" {
						statusCaption = "点击「继续思考」会立即唤醒分身深入推进并输出书房成果"
					} else {
						statusCaption = "继续思考会安排复看，不立即发消息"
					}
				default:
					statusCaption = "自主思考未运行，复看安排仅保存"
				}
				ui.Text(statusCaption).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
}

// --- Sub-Tab 1: 心流与惦记 (1:1 Mindstream.tsx flow section) ---

func (p *Page) renderSelfFlowSection(
	pal theme.Palette,
	ns nsPalette,
	snap pageSnapshot,
	draftTopics, recentTopics, researchTopics []api.NoosphereSelfFlowTopic,
	isRunningNow bool,
) {
	if snap.selfFlowErr != "" && !snap.selfLoadedFlow {
		nsBanner(ns, "心流读取失败，请刷新重试。", "error")
		return
	}
	if !snap.selfLoadedFlow && !snap.selfLoadedSelf && snap.loadingSelf {
		ui.Text("正在读取…").Style(s.FontSize(12.5), s.TextColor(ns.inkMuted))
		return
	}

	flow := snap.selfFlow
	selfData := snap.selfState
	act := selfData.Activity
	busy := snap.loadingSelf || snap.busyAction != ""

	allRuns := flow.Runs
	if len(allRuns) == 0 && act != nil {
		allRuns = act.AgentRuns
	}

	ui.Column().Key("ns-flow-root").Style(s.Width(s.Fill), s.Gap(18)).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(ns, snap.selfActionErr, "error")
		}
		if snap.selfActionNotice != "" {
			nsBanner(ns, snap.selfActionNotice, "status")
		}
		if flow.TravelRunning {
			destHint := ""
			if strings.TrimSpace(flow.TravelDest) != "" {
				destHint = fmt.Sprintf("（%s）", flow.TravelDest)
			}
			nsBanner(ns, fmt.Sprintf("分身正在外头放风%s，稍后寄回一张 35mm 胶片明信片…", destHint), "status")
		}

		// Latest postcard highlight card
		if flow.LatestPostcard != nil {
			p.renderPostcardCard(ns, snap, *flow.LatestPostcard, flow.Revision, true, busy, selfData.Paused)
		}

		// Latest dream highlight card
		if flow.LatestDream != nil {
			p.renderDreamCard(ns, snap, *flow.LatestDream, flow.Revision, true, busy, selfData.Paused)
		}

		// 帮我惦记 capture box (when generation > 0)
		if selfData.Generation > 0 {
			p.renderFlowCaptureBox(pal, ns, snap, busy)
		}

		// 2-Column Editorial Split (1.65fr main streams | 1fr 04 已经放下 archive rail)
		ui.Row().Key("ns-flow-grid").
			Style(s.Width(s.Fill), s.Align(s.Start)).
			Children(func() {
				// Main column: 想和你聊聊 -> 最近在想 -> 正在探索 (exact Mindstream.tsx order: renderSection(2), renderSection(0), renderSection(1))
				ui.Column().
					Style(s.Grow(1.65), s.MinWidth(0), s.Padding(0, 32, 0, 0), s.Gap(28)).
					Children(func() {
						p.renderFlowTopicStream(ns, snap, "draft", "想和你聊聊", "已准备好简短草稿", "没有未发草稿。", draftTopics, allRuns, isRunningNow, busy, true)
						p.renderFlowTopicStream(ns, snap, "recent", "最近在想", "持续观察与校准中", "还没有待复看的想法。", recentTopics, allRuns, isRunningNow, busy, false)
						p.renderFlowTopicStream(ns, snap, "research", "正在探索", "已授权课题研究 · 成品归档于私人书房", "目前没有研究课题。", researchTopics, allRuns, isRunningNow, busy, false)
					})

				// Side rail: 04 已经放下
				ui.Column().Key("ns-flow-archive-rail").
					Style(s.Grow(1), s.MinWidth(250), s.Padding(4, 0, 0, 28), s.BorderColor(ns.hairline), s.Gap(14), s.BorderWidth(0, 0, 0, 1)).
					Children(func() {
						ui.Row().Style(s.Gap(10), s.Align(s.Baseline)).Children(func() {
							ui.Text("04").Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(560), s.TextColor(ns.gold), s.SingleLine(true))
							ui.Textf("已经放下 · %d", len(flow.Released)).Style(s.FontSize(17), s.FontWeight(620), s.TextColor(ns.ink), s.SingleLine(true))
						})
						ui.Text("近 30 天的普通话题。重拾将新建惦记，不恢复旧笔记或研究授权。").
							Style(s.FontSize(12.5), s.LineHeight(1.55), s.TextColor(ns.inkMuted))

						if len(flow.Released) == 0 {
							ui.Box().
								Style(s.Width(s.Fill), s.Padding(16, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
								Children(func() {
									ui.Text("近期没有放下的话题。").Style(s.FontSize(13), s.TextColor(ns.inkSoft))
								})
						} else {
							ui.Column().Style(s.Width(s.Fill)).Children(func() {
								for _, rel := range flow.Released {
									rel := rel
									ui.Row().Key("ns-rel-"+rel.ID).
										Style(s.Width(s.Fill), s.Padding(13, 0), s.Gap(12), s.BorderColor(ns.hairlineSoft), s.Align(s.Start), s.BorderWidth(1, 0, 0, 0)).
										Children(func() {
											ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
												ui.Text(rel.Title).Style(s.FontSize(13.5), s.FontWeight(560), s.TextColor(ns.ink), s.LineHeight(1.45))
												scope := strings.TrimSpace(rel.Realm)
												if scope == "" {
													scope = "全局"
												}
												kind := "主动放下"
												if rel.Faded {
													kind = "自然淡出"
												}
												meta := fmt.Sprintf("%s · %s · %s", scope, kind, formatSelfDateTime(rel.At))
												ui.Text(meta).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft), s.LineHeight(1.45))
											})
											reopenBtn := nsButton(ns, "ns-reopen-"+rel.ID, "", "重新惦记", nsBtnNeutral, true, busy)
											reopenBtn.OnClick(func() {
												if busy {
													return
												}
												p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
													"action":   "reopen",
													"topic_id": rel.ID,
													"revision": flow.Revision,
												}, "已安排复看。")
											})
										})
								}
							})
						}
					})
			})
	})
}

func (p *Page) renderFlowCaptureBox(pal theme.Palette, ns nsPalette, snap pageSnapshot, busy bool) {
	selfData := snap.selfState
	flow := snap.selfFlow
	act := selfData.Activity
	if p.flowHoursBuf == "" {
		p.flowHoursBuf = "24"
	}

	hoursOpts := []struct {
		val   string
		label string
	}{
		{"0", "立即交办（马上开始）"},
		{"1", "1 小时后"},
		{"24", "明天"},
		{"72", "3 天后"},
		{"168", "一周后"},
	}
	hoursLabel := "明天"
	for _, opt := range hoursOpts {
		if opt.val == p.flowHoursBuf {
			hoursLabel = opt.label
			break
		}
	}

	// Authorized realms for dropdown
	var authRealms []string
	for _, rid := range selfData.RealmIDs {
		if _, ok := selfData.Sources[rid]; ok {
			authRealms = append(authRealms, rid)
		}
	}
	realmLabel := "全局识海"
	if p.flowRealmBuf != "" {
		if lbl, ok := selfData.Sources[p.flowRealmBuf]; ok {
			realmLabel = lbl
		} else {
			p.flowRealmBuf = ""
		}
	}

	topicSig := p.textSig(sigFlowTopic)

	submitRemember := func() {
		txt := strings.TrimSpace(p.textVal(sigFlowTopic))
		if txt == "" || busy {
			return
		}
		hrs, _ := strconv.Atoi(p.flowHoursBuf)
		payload := map[string]any{
			"action":   "remember",
			"revision": selfData.Revision,
			"topic":    txt,
			"hours":    hrs,
		}
		if p.flowHoursBuf == "0" {
			payload["immediate"] = true
		}
		if p.flowRealmBuf != "" {
			payload["realm_id"] = p.flowRealmBuf
		}
		toast := "已记下惦记"
		if p.flowHoursBuf == "0" {
			toast = "已立即交办给分身"
		}
		p.dispatchSelfAction(payload, toast, snap.activeRealmID, true)
	}

	ui.Column().Key("ns-flow-capture-box").
		Style(s.Width(s.Fill), s.Padding(16, 18), s.Radius(4), s.Background(ns.subtle), s.BorderWidth(1), s.BorderColor(ns.hairline), s.Gap(12)).
		Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				ui.Text("帮我惦记").Style(s.FontSize(12), s.FontWeight(620), s.TextColor(ns.ink))
				inp := nsInput(ns, "ns-flow-topic-input", topicSig, "下次想再看什么？")
				inp.Style(s.Width(s.Fill))
				inp.OnSubmit(func() {
					submitRemember()
				})
				ui.Text("复看机会，非硬性闹钟；可随时在下方升格为研究课题。").Style(s.FontSize(12), s.TextColor(ns.inkMuted))
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.End), s.Wrap(true)).Children(func() {
				if len(authRealms) > 0 {
					ui.Column().Style(s.Width(200), s.Gap(5)).Children(func() {
						ui.Text("话题归属").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ns.ink))
						sel := nsSelectBtn(ns, "ns-flow-realm-sel", "话题归属", realmLabel, busy || selfData.Stale)
						if !busy && !selfData.Stale {
							sel.PopoverMenuButton(func(m *ui.Menu) {
								m.Item("全局识海").Radio(p.flowRealmBuf == "").OnClick(func() {
									p.flowRealmBuf = ""
									p.bump()
								})
								for _, rid := range authRealms {
									id := rid
									name := selfData.Sources[id]
									m.Item(name).Radio(p.flowRealmBuf == id).OnClick(func() {
										p.flowRealmBuf = id
										p.bump()
									})
								}
							}, popoverMenuOpts(pal))
						}
					})
				}

				ui.Column().Style(s.Width(210), s.Gap(5)).Children(func() {
					ui.Text("推进时机").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ns.ink))
					sel := nsSelectBtn(ns, "ns-flow-hours-sel", "推进时机", hoursLabel, busy)
					if !busy {
						sel.PopoverMenuButton(func(m *ui.Menu) {
							for _, opt := range hoursOpts {
								v := opt.val
								m.Item(opt.label).Radio(p.flowHoursBuf == v).OnClick(func() {
									p.flowHoursBuf = v
									p.bump()
								})
							}
						}, popoverMenuOpts(pal))
					}
				})

				btnLbl := "记下"
				if p.flowHoursBuf == "0" {
					btnLbl = "立即交办"
				}
				hasTopic := ui.NewMemo(func() bool {
					return strings.TrimSpace(topicSig.Get()) != ""
				})
				ui.Dynamic(func() {
					canSubmit := !busy && hasTopic.Get()
					subBtn := nsButton(ns, "ns-flow-remember-submit", "", btnLbl, nsBtnPrimary, false, !canSubmit)
					subBtn.OnClick(func() {
						if canSubmit {
							submitRemember()
						}
					})
				})

				if len(flow.Topics) > 0 || len(flow.Released) > 0 {
					running := act != nil && act.Running
					if p.flowClearConfirm {
						confirmBtn := nsButton(ns, "ns-flow-clear-confirm", "", "确认清空旧想法", nsBtnDanger, true, busy || running)
						confirmBtn.OnClick(func() {
							if busy || running {
								return
							}
							p.flowClearConfirm = false
							p.bump()
							p.dispatchSelfAction(map[string]any{
								"action":   "clear_topics",
								"revision": selfData.Revision,
							}, "已清空旧想法并重置对话上下文", snap.activeRealmID, false)
						})
						cancelBtn := nsButton(ns, "ns-flow-clear-cancel", "", "取消", nsBtnGhost, true, false)
						cancelBtn.OnClick(func() {
							p.flowClearConfirm = false
							p.bump()
						})
					} else {
						clrBtn := nsButton(ns, "ns-flow-clear-topics", "", "清空想法重置", nsBtnGhost, true, busy || running)
						clrBtn.Tooltip("清空所有活跃与归档想法，并重置分身对话上下文（保留你已收藏的书房成果）")
						clrBtn.OnClick(func() {
							if busy || running {
								return
							}
							p.flowClearConfirm = true
							p.bump()
						})
					}
				}
			})
		})
}

func (p *Page) renderFlowTopicStream(
	ns nsPalette,
	snap pageSnapshot,
	sectionKey, title, subtitle, emptyText string,
	items []api.NoosphereSelfFlowTopic,
	allRuns []api.NoosphereSelfRunRecord,
	isRunningNow, busy, isFirst bool,
) {
	selfData := snap.selfState
	flow := snap.selfFlow
	act := selfData.Activity

	secAttrs := []s.Attr{s.Width(s.Fill), s.Gap(12)}
	if !isFirst {
		secAttrs = append(secAttrs, s.Padding(22, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(ns.hairline))
	} else {
		secAttrs = append(secAttrs, s.Padding(4, 0, 0, 0))
	}
	sec := ui.Column().Key("ns-stream-" + sectionKey).Style(secAttrs...)

	sec.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Textf("%s · %d", title, len(items)).Style(s.FontSize(17.5), s.FontWeight(630), s.TextColor(ns.ink), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			ui.Text(subtitle).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true))
		})

		if len(items) == 0 {
			ui.Box().
				Style(s.Width(s.Fill), s.Padding(16, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					ui.Text(emptyText).Style(s.FontSize(13), s.TextColor(ns.inkSoft))
				})
			return
		}

		for idx, t := range items {
			t := t
			var selfTopic *api.NoosphereSelfTopic
			if act != nil {
				for i := range act.Topics {
					if act.Topics[i].ID == t.ID {
						selfTopic = &act.Topics[i]
						break
					}
				}
			}
			var linkedBook *api.NoosphereSelfBook
			for i := range selfData.Books {
				b := &selfData.Books[i]
				if (b.TopicID != "" && b.TopicID == t.ID) || b.Title == t.Title {
					linkedBook = b
					break
				}
			}
			var topicRuns []api.NoosphereSelfRunRecord
			for _, r := range allRuns {
				if r.TopicID == t.ID {
					topicRuns = append(topicRuns, r)
				}
			}
			var latestRun *api.NoosphereSelfRunRecord
			if len(topicRuns) > 0 {
				latestRun = &topicRuns[0]
			}
			topicRunning := (latestRun != nil && latestRun.State == "running") || (isRunningNow && t.Urgent)
			latestDur := ""
			if latestRun != nil {
				latestDur = formatSelfDuration(latestRun.StartedAt, latestRun.FinishedAt)
			}
			hideLongStudyNote := t.Research && linkedBook != nil

			sourceLabel := "自主想法"
			switch {
			case t.Research:
				sourceLabel = "研究课题"
			case t.User:
				sourceLabel = "你交代的"
			case t.Follow:
				sourceLabel = "长期关注"
			}
			realmLabel := strings.TrimSpace(t.Realm)
			if realmLabel == "" {
				realmLabel = "全局"
			}

			// Numbered editorial entry row (01, 02, ...)
			ui.Row().Key("ns-entry-"+t.ID).
				Style(s.Width(s.Fill), s.Padding(18, 0), s.Gap(14), s.BorderColor(ns.hairline), s.Align(s.Start), s.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					ui.Box().Style(s.Width(28), s.Padding(3, 0, 0, 0), s.NoShrink(true)).Children(func() {
						ui.Textf("%02d", idx+1).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(550), s.TextColor(ns.gold), s.SingleLine(true))
					})

					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(10)).Children(func() {
						// Top meta row: pills + checked_at
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
							nsPill(ns, realmLabel, nsPillCobalt, false)
							srcTone := nsPillDefault
							if t.Research || t.Draft != "" {
								srcTone = nsPillGold
							}
							nsPill(ns, sourceLabel, srcTone, false)
							if topicRunning {
								nsPill(ns, "思考中…", nsPillGold, false)
							} else if latestRun != nil {
								rt := nsPillDefault
								if latestRun.State == "failed" || latestRun.State == "uncertain" {
									rt = nsPillGold
								}
								lbl := selfRunStateLabel(latestRun.State)
								if latestDur != "" {
									lbl += " · " + latestDur
								}
								nsPill(ns, lbl, rt, false)
							}
							if linkedBook != nil {
								bookID := linkedBook.ID
								bookLink := nsGoldLink(ns, "ns-topic-book-"+t.ID, "书房成果："+linkedBook.Status, true, 12)
								bookLink.OnClick(func() {
									p.openBookInStudy(bookID, snap)
								})
							} else if latestRun != nil && latestRun.State == "completed" && latestRun.BookID == "" {
								ui.Text("本轮未写入书房").Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft), s.SingleLine(true))
							}
							ui.Box().Style(s.Grow(1))
							if t.CheckedAt > 0 {
								ui.Text(formatSelfDateTime(t.CheckedAt)).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft), s.SingleLine(true))
							}
						})

						// Title row (with optional 交办中 pill)
						ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center), s.Wrap(true)).Children(func() {
							if t.Urgent {
								nsPill(ns, "交办中", nsPillGold, false)
							}
							ui.Text(t.Title).Style(s.FontSize(16.5), s.FontWeight(630), s.LineHeight(1.4), s.TextColor(ns.ink))
						})

						// Deliverables badges
						if len(t.Deliverables) > 0 {
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
								for _, d := range t.Deliverables {
									kindLbl := "文件"
									switch d.Kind {
									case "session":
										kindLbl = "会话"
									case "project":
										kindLbl = "项目"
									case "bot":
										kindLbl = "Bot"
									case "proposal":
										kindLbl = "提案"
									}
									nsPill(ns, kindLbl+" · "+d.Label, nsPillGold, false)
								}
							})
						}

						// Unsent draft callout
						if strings.TrimSpace(t.Draft) != "" {
							nsCallout(ns, "未发送草稿", "未发送："+t.Draft, false)
						}

						// 暂时判断 / 待核实 KV grid
						if hideLongStudyNote {
							if strings.TrimSpace(t.Question) != "" {
								nsKVBox(ns, "待核实："+t.Question)
							}
						} else if strings.TrimSpace(t.Note) != "" || strings.TrimSpace(t.Question) != "" {
							ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Start)).Children(func() {
								if strings.TrimSpace(t.Note) != "" {
									ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
										nsKVBox(ns, "暂时判断："+t.Note)
									})
								}
								if strings.TrimSpace(t.Question) != "" {
									ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
										nsKVBox(ns, "待核实："+t.Question)
									})
								}
							})
						}

						// Inline ResearchTopic (when study enabled and topic has no signal_ref)
						if act != nil && act.Study && selfTopic != nil && selfTopic.SignalRef == "" {
							canEnableAgent := act.Enabled && !selfData.Paused && act.DailyLimit >= 2
							p.renderResearchTopic(ns, *selfTopic, selfData.Revision, canEnableAgent, busy || (selfData.Paused && !selfTopic.Research), snap.activeRealmID)
						}

						// Inline TopicFeedback disclosure
						if selfTopic != nil {
							p.renderTopicFeedback(ns, "flow-"+t.ID, *selfTopic, "", selfData.Revision, busy, snap.activeRealmID)
						}

						// Collapsible Execution History & Origin disclosure
						discLabel := "为什么想到这个？"
						if len(topicRuns) > 0 {
							discLabel = fmt.Sprintf("执行记录与来源（%d 次）", len(topicRuns))
						}
						runsOpen := p.flowRunsOpen[t.ID]
						p.renderDisclosure(ns, "ns-runs-disc-"+t.ID, discLabel, runsOpen, func(next bool) {
							p.flowRunsOpen[t.ID] = next
							p.bump()
						}, func() {
							originTxt := strings.TrimSpace(t.Origin)
							if originTxt == "" {
								switch {
								case t.User:
									originTxt = "你交代的惦记"
								case t.Follow:
									originTxt = "你关注的话题"
								default:
									originTxt = "暂无触发记录"
								}
							}
							if t.CheckedAt > 0 {
								originTxt += " · " + formatSelfDateTime(t.CheckedAt)
							}
							ui.Text(originTxt).Style(s.FontSize(12.5), s.TextColor(ns.inkMuted), s.LineHeight(1.55))
							if strings.TrimSpace(t.Basis) != "" {
								ui.Text("依据："+t.Basis).Style(s.FontSize(12.5), s.TextColor(ns.inkMuted), s.LineHeight(1.55))
							}
							if strings.TrimSpace(t.Previous) != "" {
								ui.Text("原判断："+t.Previous).Style(s.FontSize(12.5), s.TextColor(ns.inkMuted), s.LineHeight(1.55))
							}
							if len(topicRuns) > 0 {
								ui.Column().
									Style(s.Width(s.Fill), s.Margin(4, 0, 0, 0), s.Padding(6, 0, 0, 0), s.BorderColor(ns.hairline), s.Gap(6), s.BorderWidth(1, 0, 0, 0)).
									Children(func() {
										limit := min(5, len(topicRuns))
										for _, run := range topicRuns[:limit] {
											run := run
											dur := formatSelfDuration(run.StartedAt, run.FinishedAt)
											ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
												ui.Text(formatSelfDateTime(run.StartedAt)).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft), s.SingleLine(true))
												if run.Trigger != "" {
													nsPill(ns, run.Trigger, nsPillDefault, false)
												}
												stTone := nsPillDefault
												if run.State == "running" || run.State == "failed" {
													stTone = nsPillGold
												}
												stTxt := selfRunStateLabel(run.State)
												if dur != "" {
													stTxt += " · " + dur
												}
												nsPill(ns, stTxt, stTone, false)
												if run.BookID != "" {
													bl := nsGoldLink(ns, "ns-run-book-"+run.ID, "看书房成果", true, 11.5)
													bl.OnClick(func() {
														p.openBookInStudy(run.BookID, snap)
													})
												}
												if run.Summary != "" {
													ui.Text(run.Summary).Style(s.FontSize(12), s.TextColor(ns.inkMuted))
												}
											})
										}
									})
							}
						})

						// Footer row: clock + due time + actions
						ui.Row().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(10), s.Align(s.Center), s.Wrap(true)).Children(func() {
							ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
								if ic := theme.Icon("clock"); ic != nil {
									ui.Icon(ic).Style(s.FontSize(12), s.TextColor(ns.inkSoft), s.NoShrink(true))
								}
								dueTxt := "未安排复看"
								if t.Due > 0 {
									prefix := "最早复看"
									if t.Snoozed {
										prefix = "搁置到"
									}
									dueTxt = prefix + " " + formatSelfDateTime(t.Due)
								}
								if t.AsideOnly {
									dueTxt += " · 不单独提醒"
								}
								ui.Text(dueTxt).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true))
							})

							ui.Box().Style(s.Grow(1))

							ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
								if linkedBook != nil {
									bookID := linkedBook.ID
									btn := nsButton(ns, "ns-goto-book-"+t.ID, "", "去书房看成果", nsBtnNeutral, true, false)
									btn.OnClick(func() {
										p.openBookInStudy(bookID, snap)
									})
								}
								if t.Contacted {
									chatBtn := nsButton(ns, "ns-chat-topic-"+t.ID, "", "接着聊", nsBtnPrimary, true, false)
									chatBtn.OnClick(func() {
										p.openSelfInbox(t.ID, t.Title)
									})
								}
								revBtn := nsButton(ns, "ns-revisit-"+t.ID, "", "继续思考", nsBtnNeutral, true, busy)
								revBtn.OnClick(func() {
									if busy {
										return
									}
									p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
										"action":   "revisit",
										"topic_id": t.ID,
										"revision": flow.Revision,
									}, "已安排复看。")
								})
								snzBtn := nsButton(ns, "ns-snooze-"+t.ID, "", "搁置一天", nsBtnGhost, true, busy)
								snzBtn.OnClick(func() {
									if busy {
										return
									}
									p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
										"action":   "snooze",
										"topic_id": t.ID,
										"hours":    24,
										"revision": flow.Revision,
									}, "已搁置一天。")
								})
								relBtn := nsButton(ns, "ns-release-"+t.ID, "", "放下", nsBtnGhost, true, busy)
								relBtn.OnClick(func() {
									if busy {
										return
									}
									p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
										"action":   "release",
										"topic_id": t.ID,
										"revision": flow.Revision,
									}, "已放下话题。")
								})
							})
						})
					})
				})
		}
	})
}

func (p *Page) renderDisclosure(ns nsPalette, key, summary string, open bool, onToggle func(bool), bodyFn func()) {
	ui.Column().Key(key).
		Style(s.Width(s.Fill), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				btn := ui.ButtonBase().Key(key+"-sum").
					Style(s.Padding(7, 0), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
					Group().
					Role(ui.RoleButton).
					Label(summary)

				btn.Children(func() {
					ui.Text(summary).Style(s.FontSize(12), s.FontWeight(560), s.TextColor(ns.inkMuted), s.GroupHover(s.TextColor(ns.ink)), s.SingleLine(true))
					iconName := "chevron-down"
					if open {
						iconName = "chevron-up"
					}
					if ic := theme.Icon(iconName); ic != nil {
						ui.Icon(ic).Style(s.FontSize(13), s.TextColor(ns.inkSoft), s.NoShrink(true))
					}
				})
				if onToggle != nil {
					btn.OnClick(func() {
						onToggle(!open)
					})
				}
			})
			if open && bodyFn != nil {
				ui.Column().
					Style(s.Width(s.Fill), s.Padding(6, 0, 10, 14), s.BorderColor(ns.hairline), s.Gap(7), s.BorderWidth(0, 0, 0, 1)).
					Children(bodyFn)
			}
		})
}

// --- Async Mutations, Polling & Legacy Cross-Tab Helpers ---

func (p *Page) syncSelfPolling(active bool, realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	if !active {
		if p.selfPollCancel != nil {
			p.selfPollCancel()
			p.selfPollCancel = nil
			p.selfPollRealm = ""
		}
		p.mu.Unlock()
		return
	}
	if p.selfPollCancel != nil && p.selfPollRealm == realmID {
		p.mu.Unlock()
		return
	}
	if p.selfPollCancel != nil {
		p.selfPollCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.selfPollCancel = cancel
	p.selfPollRealm = realmID
	p.mu.Unlock()

	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap := p.snapshot()
				if snap.activeTab != state.NoosphereTabFlow {
					p.mu.Lock()
					if p.selfPollCancel != nil {
						p.selfPollCancel()
						p.selfPollCancel = nil
						p.selfPollRealm = ""
					}
					p.mu.Unlock()
					return
				}
				p.loadSelfChamber(realmID)
			}
		}
	}()
}

func (p *Page) dispatchSelfAction(payload map[string]any, toastMsg, realmID string, clearForm bool) {
	if !canFetchClient(p.client) {
		return
	}
	actName, _ := payload["action"].(string)
	p.mu.Lock()
	p.busyAction = "self:" + actName
	p.selfActionErr = ""
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := aiLongCtx()
		defer cancel()
		updated, err := p.client.UpdateNoosphereSelf(ctx, payload)
		if err != nil {
			p.mu.Lock()
			p.busyAction = ""
			p.selfActionErr = err.Error()
			p.mu.Unlock()
			if p.store != nil {
				p.store.PushToast("操作失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.loadSelfChamber(realmID)
			return
		}
		p.mu.Lock()
		p.busyAction = ""
		p.selfState = updated
		p.selfLoadedSelf = true
		p.selfActionErr = ""
		if toastMsg != "" {
			p.selfActionNotice = toastMsg
		}
		if clearForm {
			p.clearFlowTopicForm = true
		}
		if actName == "initialize" || actName == "refresh" || actName == "set_senses" {
			p.selfResetScopeDraft = true
		}
		p.mu.Unlock()
		if p.store != nil && toastMsg != "" {
			p.store.PushToast(toastMsg, state.ToastSuccess, 2200*time.Millisecond)
		}
		// Refresh flow + unread count so Mindstream reflects updates immediately.
		flowCtx, flowCancel := apiCtx()
		defer flowCancel()
		if flow, fErr := p.client.GetNoosphereSelfFlow(flowCtx, realmID); fErr == nil {
			p.mu.Lock()
			p.selfFlow = flow
			p.selfLoadedFlow = true
			p.mu.Unlock()
		}
		if actName == "propose_goal" || actName == "propose_insight" {
			p.loadOverview(p.currentActiveRealmID())
		}
		p.notifyUI()
	}()
}

func (p *Page) dispatchSelfFlowAction(realmID string, payload map[string]any, notice string) {
	if !canFetchClient(p.client) {
		return
	}
	actName, _ := payload["action"].(string)
	p.mu.Lock()
	p.busyAction = "flow:" + actName
	p.selfActionErr = ""
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := aiLongCtx()
		defer cancel()
		flow, err := p.client.UpdateNoosphereSelfFlow(ctx, realmID, payload)
		if err != nil {
			p.mu.Lock()
			p.busyAction = ""
			p.selfActionErr = err.Error()
			p.mu.Unlock()
			if p.store != nil {
				p.store.PushToast("操作失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.loadSelfChamber(realmID)
			return
		}
		p.mu.Lock()
		p.busyAction = ""
		p.selfFlow = flow
		p.selfLoadedFlow = true
		p.selfActionErr = ""
		p.selfActionNotice = notice
		p.mu.Unlock()
		if p.store != nil && notice != "" {
			p.store.PushToast(notice, state.ToastSuccess, 2*time.Second)
		}
		// Sync full self state too (keeps books, dreams, postcards, topics in sync).
		selfCtx, selfCancel := apiCtx()
		defer selfCancel()
		if selfInfo, sErr := p.client.GetNoosphereSelf(selfCtx); sErr == nil {
			p.mu.Lock()
			p.selfState = selfInfo
			p.selfLoadedSelf = true
			p.mu.Unlock()
		}
		p.notifyUI()
	}()
}

func (p *Page) openBookInStudy(bookID string, snap pageSnapshot) {
	p.studySelectedID = bookID
	p.studyConfirmDelID = ""
	p.studyTryInput = ""
	p.setTextVal(sigStudyTryInput, "")
	p.mu.Lock()
	p.selfStudyTryResult = ""
	p.selfStudyTryErr = ""
	p.mu.Unlock()
	p.selfSection = "study"
	p.ensureStudyArtifactLoaded(bookID, snap)
	p.bump()
}

// --- Shared Decision / Briefing / Nightly-Dreamer Helpers (used by council.go & pulse.go) ---

func (p *Page) createDecision(req api.NoosphereCreateDecisionRequest) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.decisions.Items = append([]api.NoosphereDecisionRecord{{
			ID:          fmt.Sprintf("dec-local-%d", time.Now().UnixNano()),
			RealmID:     req.RealmID,
			Title:       req.Title,
			Verdict:     req.Verdict,
			Outcome:     "pending",
			ReviewDueAt: time.Now().AddDate(0, 0, max(req.ReviewDays, 14)).Format("2006-01-02"),
			DecidedAt:   time.Now().Format(time.RFC3339),
		}}, p.decisions.Items...)
		p.clearDecisionForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		dec, err := p.client.CreateNoosphereDecision(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("记录决策失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.decisions.Items = append([]api.NoosphereDecisionRecord{dec}, p.decisions.Items...)
		p.clearDecisionForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已记录新决策并设定回访提醒", state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadCouncil(p.currentActiveRealmID())
	}()
}

func (p *Page) calibrateDecision(id, outcome, lesson, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.decisions.Items {
			if p.decisions.Items[i].ID == id {
				p.decisions.Items[i].Outcome = outcome
				p.decisions.Items[i].Lesson = lesson
			}
		}
		p.clearDecisionForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.CalibrateNoosphereDecision(ctx, id, outcome, lesson)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("复盘决策失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		for i := range p.decisions.Items {
			if p.decisions.Items[i].ID == id {
				p.decisions.Items[i] = updated
			}
		}
		p.clearDecisionForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已保存决策复盘结果", state.ToastSuccess, 2*time.Second)
		}
		p.loadCouncil(p.currentActiveRealmID())
	}()
}

func (p *Page) generateBriefing(req api.NoosphereGenerateBriefingRequest) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "briefing"
	p.mu.Unlock()
	p.localRev().Notify()
	go func() {
		ctx, cancel := aiLongCtx()
		defer cancel()
		br, err := p.client.GenerateNoosphereBriefing(ctx, req)
		p.mu.Lock()
		p.busyAction = ""
		if err == nil {
			p.briefings = append([]api.NoosphereBattleBriefing{br}, p.briefings...)
			p.clearBriefingForm = true
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("生成简报失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
		} else if p.store != nil {
			p.store.PushToast("已生成简报: "+br.Title, state.ToastSuccess, 2500*time.Millisecond)
		}
		p.notifyUI()
	}()
}

func (p *Page) runDream(realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "dream"
	p.mu.Unlock()
	p.localRev().Notify()
	go func() {
		ctx, cancel := aiLongCtx()
		defer cancel()
		run, err := p.client.RunNoosphereDream(ctx, realmID, true)
		p.mu.Lock()
		p.busyAction = ""
		if err == nil {
			p.dreamRuns = append([]api.NoosphereDreamRun{run}, p.dreamRuns...)
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("梦境整理失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
		} else if p.store != nil {
			p.store.PushToast(fmt.Sprintf("梦境整理完成：新提案 %d 条", run.CreatedProposals), state.ToastSuccess, 3*time.Second)
		}
		p.notifyUI()
		if err == nil {
			// NS-08: Refresh overview so newly created proposals and warmed briefings become visible immediately.
			p.loadOverview(p.currentActiveRealmID())
		}
	}()
}
