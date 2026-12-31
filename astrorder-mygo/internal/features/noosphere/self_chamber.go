package noosphere

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- Gallery Editorial Design Tokens (1:1 noosphereSelf.css) ---

type nsPalette struct {
	canvas       ui.Color
	surface      ui.Color
	subtle       ui.Color
	alt          ui.Color
	hairline     ui.Color
	hairlineSoft ui.Color
	ink          ui.Color
	inkBody      ui.Color
	inkMuted     ui.Color
	inkSoft      ui.Color
	gold         ui.Color
	goldInk      ui.Color
	goldSoft     ui.Color
	goldBorder   ui.Color
	teal         ui.Color
	tealSoft     ui.Color
	tealBorder   ui.Color
	danger       ui.Color
	dangerSoft   ui.Color
	dangerBorder ui.Color
}

func nsTokens(dark bool) nsPalette {
	if dark {
		return nsPalette{
			canvas:       ui.Hex("#0F1115"),
			surface:      ui.Hex("#111317"),
			subtle:       ui.Hex("#171A20"),
			alt:          ui.Hex("#1B1F27"),
			hairline:     ui.RGBA(255, 255, 255, 0.11),
			hairlineSoft: ui.RGBA(255, 255, 255, 0.07),
			ink:          ui.Hex("#F4F4F4"),
			inkBody:      ui.Hex("#E4E4E7"),
			inkMuted:     ui.Hex("#A1A1AA"),
			inkSoft:      ui.Hex("#71717A"),
			gold:         ui.Hex("#D4A843"),
			goldInk:      ui.Hex("#E8C468"),
			goldSoft:     ui.RGBA(212, 168, 67, 0.14),
			goldBorder:   ui.RGBA(212, 168, 67, 0.34),
			teal:         ui.Hex("#4ADE80"),
			tealSoft:     ui.RGBA(74, 222, 128, 0.14),
			tealBorder:   ui.RGBA(74, 222, 128, 0.28),
			danger:       ui.Hex("#F87171"),
			dangerSoft:   ui.RGBA(248, 113, 113, 0.14),
			dangerBorder: ui.RGBA(248, 113, 113, 0.32),
		}
	}
	return nsPalette{
		canvas:       ui.Hex("#FFFFFF"),
		surface:      ui.Hex("#FFFFFF"),
		subtle:       ui.Hex("#F7F7F8"),
		alt:          ui.Hex("#F3F3F4"),
		hairline:     ui.Hex("#E5E5E5"),
		hairlineSoft: ui.Hex("#EEEEEE"),
		ink:          ui.Hex("#000000"),
		inkBody:      ui.Hex("#1A1A1A"),
		inkMuted:     ui.Hex("#595959"),
		inkSoft:      ui.Hex("#8A8A8A"),
		gold:         ui.Hex("#B8860B"),
		goldInk:      ui.Hex("#7B5800"),
		goldSoft:     ui.RGBA(184, 134, 11, 0.08),
		goldBorder:   ui.RGBA(184, 134, 11, 0.28),
		teal:         ui.Hex("#17844B"),
		tealSoft:     ui.RGBA(23, 132, 75, 0.09),
		tealBorder:   ui.RGBA(23, 132, 75, 0.25),
		danger:       ui.Hex("#BA1A1A"),
		dangerSoft:   ui.RGBA(186, 26, 26, 0.07),
		dangerBorder: ui.RGBA(186, 26, 26, 0.32),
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

func nsButton(c *ui.Context, ns nsPalette, key, iconName, label string, style nsBtnStyle, sm bool, disabled bool) ui.Element {
	h := float32(32)
	px := float32(13)
	fs := float32(12.5)
	if sm {
		h = 28
		px = 10
		fs = 12
	}
	if style == nsBtnGhost {
		px = 8
	}

	var bg, border, fg ui.Color
	hasBorder := true
	weight := 520
	switch style {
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

	if key != "" {
		c = c.Key(key)
	}
	btn := ui.ButtonBase(c).
		Height(h).
		Padding(0, px).
		Gap(5).
		Radius(4).
		AlignItems(ui.Center).
		Role(ui.RoleButton).
		Label(label).
		Shrink(0)
	if disabled {
		btn.Opacity(0.42)
	} else {
		btn.Cursor(ui.CursorPointer)
	}
	if bg.A > 0 {
		btn.Background(bg)
	}
	if hasBorder {
		btn.Border(1, border)
	}
	if !disabled && btn.Hovered() {
		switch style {
		case nsBtnPrimary:
			btn.Opacity(0.84)
		case nsBtnGhost:
			btn.Background(ns.subtle)
			fg = ns.ink
		case nsBtnDanger:
			btn.Background(ns.danger).Border(1, ns.danger)
			fg = ui.Hex("#FFFFFF")
		default:
			btn.Background(ns.subtle).Border(1, ns.ink)
			fg = ns.ink
		}
	}
	btn.Children(func() {
		if iconName != "" {
			if ic := theme.Icon(iconName); ic != nil {
				ui.Icon(c, ic).FontSize(13).TextColor(fg).Shrink(0)
			}
		}
		if label != "" {
			ui.Text(c, label).FontSize(fs).FontWeight(weight).TextColor(fg).SingleLine()
		}
	})
	return btn
}

func nsGoldLink(c *ui.Context, ns nsPalette, key, label string, withArrow bool, fontSize float32) ui.Element {
	if fontSize <= 0 {
		fontSize = 12.5
	}
	if key != "" {
		c = c.Key(key)
	}
	btn := ui.ButtonBase(c).
		Padding(2, 2).
		Gap(4).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(label).
		Shrink(0)
	fg := ns.goldInk
	if btn.Hovered() {
		fg = ns.gold
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(fontSize).FontWeight(580).TextColor(fg).SingleLine()
		if withArrow {
			if ic := theme.Icon("arrow-up-right"); ic != nil {
				ui.Icon(c, ic).FontSize(fontSize).TextColor(fg).Shrink(0)
			} else {
				ui.Text(c, "↗").FontSize(fontSize).TextColor(fg).SingleLine()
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

func nsPill(c *ui.Context, ns nsPalette, text string, tone nsPillTone, mono bool) {
	bg := ns.subtle
	border := ns.hairline
	fg := ns.inkMuted
	switch tone {
	case nsPillGold:
		bg = ns.goldSoft
		border = ns.goldBorder
		fg = ns.goldInk
	case nsPillCobalt:
		bg = ui.Color{}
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
	box := ui.Box(c).
		Padding(2, 7).
		Radius(3).
		Border(1, border).
		Shrink(0)
	if bg.A > 0 {
		box.Background(bg)
	}
	box.Children(func() {
		t := ui.Text(c, text).FontSize(11).FontWeight(540).TextColor(fg).SingleLine()
		if mono {
			t.Font("monospace")
		}
	})
}

func nsCallout(c *ui.Context, ns nsPalette, eyebrow, body string, teal bool) {
	ruleCol := ns.gold
	eyebrowCol := ns.goldInk
	if teal {
		ruleCol = ns.teal
		eyebrowCol = ns.teal
	}
	ui.Column(c).
		FillWidth().
		Padding(4, 0, 4, 14).
		BorderWidth(0, 0, 0, 2).
		BorderColor(ruleCol).
		Gap(3).
		Children(func() {
			if eyebrow != "" {
				ui.Text(c, eyebrow).Font("monospace").FontSize(11).FontWeight(620).TextColor(eyebrowCol).SingleLine()
			}
			ui.Text(c, body).FontSize(13).LineHeight(1.68).TextColor(ns.ink)
		})
}

func nsKVBox(c *ui.Context, ns nsPalette, text string) {
	ui.Box(c).
		FillWidth().
		Padding(4, 0, 4, 12).
		BorderWidth(0, 0, 0, 1).
		BorderColor(ns.hairline).
		Children(func() {
			ui.Text(c, text).FontSize(12.5).LineHeight(1.62).TextColor(ns.inkBody)
		})
}

func nsBanner(c *ui.Context, ns nsPalette, text string, kind string) {
	var bg, border, fg ui.Color
	switch kind {
	case "error":
		bg, border, fg = ns.dangerSoft, ns.dangerBorder, ns.danger
	case "warn":
		bg, border, fg = ns.goldSoft, ns.goldBorder, ns.ink
	default:
		bg, border, fg = ns.tealSoft, ns.tealBorder, ns.ink
	}
	ui.Box(c).
		FillWidth().
		Padding(9, 13).
		Radius(4).
		Background(bg).
		Border(1, border).
		Children(func() {
			ui.Text(c, text).FontSize(12.5).LineHeight(1.55).TextColor(fg)
		})
}

func nsSwitchRow(c *ui.Context, ns nsPalette, key, label, desc string, checked, disabled, topBorder bool, onToggle func(bool)) {
	btn := ui.ButtonBase(c.Key(key)).
		FillWidth().
		Padding(12, 4).
		Gap(16).
		AlignItems(ui.Start).
		Role(ui.RoleSwitch).
		Label(label)
	if topBorder {
		btn.BorderWidth(1, 0, 0, 0).BorderColor(ns.hairlineSoft)
	}
	if disabled {
		btn.Opacity(0.46)
	} else {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			btn.Background(ns.subtle)
		}
	}
	btn.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, label).FontSize(13).FontWeight(560).TextColor(ns.ink).LineHeight(1.45)
			if desc != "" {
				ui.Text(c, desc).FontSize(12).TextColor(ns.inkMuted).LineHeight(1.5)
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
			knobCol = ui.Hex("#FFFFFF")
		}
		ui.Box(c).
			Size(34, 19).
			Margin(2, 0, 0, 0).
			Radius(10).
			Background(trackBg).
			Shrink(0).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(r, trackBg, r.H/2)
				pt.Fill(ui.Rect{X: r.X + knobX, Y: r.Y + 2, W: 15, H: 15}, knobCol, 7.5)
			})
	})
	if !disabled && btn.Clicked() && onToggle != nil {
		onToggle(!checked)
	}
}

func nsInput(c *ui.Context, ns nsPalette, key string, val *string, placeholder string) ui.Element {
	if key != "" {
		c = c.Key(key)
	}
	return ui.TextInput(c, val).
		Placeholder(placeholder).
		PlaceholderColor(ns.inkSoft).
		Label(placeholder).
		Height(34).
		Padding(0, 11).
		Radius(4).
		Background(ns.canvas).
		Border(1, ns.hairline).
		FontSize(13).
		TextColor(ns.ink)
}

func nsTextArea(c *ui.Context, ns nsPalette, key string, val *string, placeholder string, height float32) ui.Element {
	if height <= 0 {
		height = 68
	}
	if key != "" {
		c = c.Key(key)
	}
	return ui.TextArea(c, val).
		Placeholder(placeholder).
		PlaceholderColor(ns.inkSoft).
		Label(placeholder).
		FillWidth().
		Height(height).
		Padding(8, 11).
		Radius(4).
		Background(ns.canvas).
		Border(1, ns.hairline).
		FontSize(13).
		TextColor(ns.ink)
}

func nsSelectBtn(c *ui.Context, ns nsPalette, key, ariaLabel, currentLabel string, disabled bool) ui.Element {
	if key != "" {
		c = c.Key(key)
	}
	btn := ui.ButtonBase(c).
		FillWidth().
		Height(34).
		Padding(0, 11).
		Gap(8).
		Radius(4).
		Background(ns.canvas).
		Border(1, ns.hairline).
		AlignItems(ui.Center).
		Role(ui.RoleButton).
		Label(ariaLabel)
	if disabled {
		btn.Opacity(0.48)
	} else {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			btn.Border(1, ns.ink)
		}
	}
	btn.Children(func() {
		ui.Text(c, currentLabel).Grow(1).MinWidth(0).FontSize(13).TextColor(ns.ink).SingleLine().Ellipsis("…")
		if ic := theme.Icon("chevron-down"); ic != nil {
			ui.Icon(c, ic).FontSize(13).TextColor(ns.inkSoft).Shrink(0)
		}
	})
	return btn
}

// twinGoldSigil draws the 52px astronomical concentric gold emblem matching Mindstream.tsx TwinGoldSigil.
func twinGoldSigil(c *ui.Context, ns nsPalette, active bool) {
	ui.Box(c).Size(52, 52).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
		cx := r.X + r.W*0.5
		cy := r.Y + r.H*0.5
		pt.Stroke(ui.Rect{X: cx - 24, Y: cy - 24, W: 48, H: 48}, ns.hairline, 24, 1.0)
		if active {
			pt.Stroke(ui.Rect{X: cx - 17, Y: cy - 17, W: 34, H: 34}, ns.gold, 17, 1.25)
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
		pt.Stroke(ui.Rect{X: cx - 9.5, Y: cy - 9.5, W: 19, H: 19}, ns.ink.Alpha(0.22), 9.5, 1.0)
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

func (p *Page) renderSelfTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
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
	p.syncSelfPolling(shouldPoll, snap.activeRealmID, svc)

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

	sc := ui.Scroll(c.Key("noo-twin-scroll"))
	sc.Grow(1).
		FillWidth().
		MinHeight(0).
		Background(ns.canvas).
		Children(func() {
			ui.Column(c).
				FillWidth().
				AlignItems(ui.Center).
				Padding(26, 36, 56, 36).
				Children(func() {
					ui.Column(c).
						FillWidth().
						MaxWidth(1560).
						Gap(0).
						Children(func() {
							// 1. Asymmetric 66/34 Editorial Spotlight Hero
							p.renderTwinHero(c, ns, snap, leadTopic, len(flow.Topics), len(draftTopics), len(researchTopics), isEnabled, isRunningNow, svc)

							// 2. 5 Underline Sub-Tabs Bar + Live Flow Run Status
							p.renderTwinSubTabsBar(c, ns, snap, isEnabled, isRunningNow, lastRunAt, lastRunTrigger, lastRunStatus)

							// 3. Active Sub-Tab Body
							switch p.selfSection {
							case "life":
								p.renderSelfLifeSection(c, pal, ns, snap, svc)
							case "self":
								p.renderSelfProfileSection(c, pal, ns, snap, svc)
							case "study":
								p.renderSelfStudySection(c, pal, ns, snap, svc)
							case "boundaries":
								p.renderSelfBoundariesSection(c, pal, ns, snap, svc)
							default:
								p.renderSelfFlowSection(c, pal, ns, snap, draftTopics, recentTopics, researchTopics, isRunningNow, svc)
							}
						})
				})
		})

	// Modal overlays rendered on top via ui.Overlay
	if p.selfInboxOpen {
		p.renderSelfInboxModal(c, pal, ns, snap, svc)
	}
	if p.selfPreviewImg != nil {
		p.renderSelfImageLightbox(c, pal, ns, snap, svc)
	}
}

func (p *Page) renderTwinHero(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	leadTopic *api.NoosphereSelfFlowTopic,
	activeCount, draftCount, researchCount int,
	isEnabled, isRunningNow bool,
	svc ui.Services,
) {
	act := snap.selfState.Activity
	unread := p.countUnreadSelf(snap)

	ui.Row(c.Key("ns-twin-hero")).
		FillWidth().
		Padding(4, 0, 28, 0).
		BorderWidth(0, 0, 1, 0).
		BorderColor(ns.hairline).
		AlignItems(ui.Stretch).
		Children(func() {
			// Left 66%: Eyebrow + Editorial Headline + Gold-Ruled Lead Quote
			ui.Column(c).
				Grow(1.9).
				MinWidth(0).
				Padding(0, 36, 0, 0).
				Gap(12).
				Children(func() {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, "数字分身").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.goldInk).SingleLine()
						ui.Text(c, "·").Font("monospace").FontSize(11.5).TextColor(ns.goldInk).SingleLine()
						scopeTxt := "统一视角"
						if snap.activeRealmID != "" {
							scopeTxt = "单域筛选"
						}
						ui.Text(c, scopeTxt).Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.goldInk).SingleLine()
						if snap.selfLoadedFlow || snap.selfLoadedSelf {
							ui.Text(c, "·").Font("monospace").FontSize(11.5).TextColor(ns.goldInk).SingleLine()
							runState := "自主思考未运行"
							if isEnabled {
								runState = "自主思考运行中"
							}
							ui.Text(c, runState).Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.goldInk).SingleLine()
						}
						if snap.activeRealmID != "" {
							ui.Text(c, "·").Font("monospace").FontSize(11.5).TextColor(ns.goldInk).SingleLine()
							clearLink := nsGoldLink(c, ns, "ns-hero-clear-realm", "查看全部思绪", false, 11.5)
							if clearLink.Clicked() {
								p.selectRealm("", svc)
							}
						}
					})

					headline := "安静思索中，等待值得留下的话题"
					if leadTopic != nil && strings.TrimSpace(leadTopic.Title) != "" {
						headline = leadTopic.Title
					}
					ui.Text(c, headline).
						FontSize(26).
						FontWeight(650).
						LineHeight(1.3).
						TextColor(ns.ink)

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
					ui.Box(c).
						FillWidth().
						MaxWidth(640).
						Padding(2, 0, 2, 16).
						BorderWidth(0, 0, 0, 2).
						BorderColor(ns.gold).
						Children(func() {
							ui.Text(c, leadQuote).FontSize(14).LineHeight(1.72).TextColor(ns.inkMuted)
						})
				})

			// Right 34%: Sigil + Status + Single Telemetry Line + 3 Compact Actions
			ui.Column(c).
				Grow(1).
				MinWidth(290).
				Padding(0, 0, 0, 32).
				BorderWidth(0, 0, 0, 1).
				BorderColor(ns.hairline).
				Justify(ui.Center).
				Gap(16).
				Children(func() {
					ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
						twinGoldSigil(c, ns, isEnabled)
						ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
							ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
								dotCol := ns.inkSoft
								if isEnabled {
									dotCol = ns.teal
								}
								ui.Box(c).Size(7, 7).Radius(4).Background(dotCol).Shrink(0)
								statusLbl := "静默待命"
								if isRunningNow {
									statusLbl = "数字分身思考中…"
								} else if isEnabled {
									statusLbl = "数字分身在线"
								}
								ui.Text(c, statusLbl).FontSize(13.5).FontWeight(600).TextColor(ns.ink).SingleLine()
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
								ui.Text(c, tel).Font("monospace").FontSize(11.5).TextColor(ns.inkMuted).LineHeight(1.45)
							}
						})
					})

					ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
						// SelfInbox trigger button with gold unread badge (1:1 SelfInbox placement='page')
						inboxBtn := ui.ButtonBase(c.Key("ns-open-self-inbox")).
							Height(28).
							Padding(0, 10).
							Gap(6).
							Radius(4).
							Background(ns.canvas).
							Border(1, ns.hairline).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Role(ui.RoleButton).
							Label("识海消息").
							Shrink(0)
						if inboxBtn.Hovered() {
							inboxBtn.Background(ns.subtle).Border(1, ns.ink)
						}
						inboxBtn.Children(func() {
							if ic := theme.Icon("chat"); ic != nil {
								ui.Icon(c, ic).FontSize(13.5).TextColor(ns.inkBody).Shrink(0)
							}
							ui.Text(c, "识海消息").FontSize(12).FontWeight(540).TextColor(ns.inkBody).SingleLine()
							if unread > 0 {
								ui.Box(c).
									Padding(1, 5).
									Radius(3).
									Background(ns.gold).
									Shrink(0).
									Children(func() {
										ui.Text(c, fmt.Sprintf("%d", unread)).Font("monospace").FontSize(10).FontWeight(650).TextColor(ui.Hex("#FFFFFF")).SingleLine()
									})
							}
						})
						if inboxBtn.Clicked() {
							p.openSelfInbox("", "", svc)
						}

						boundLink := nsGoldLink(c, ns, "ns-hero-boundaries", "调整边界与节律", true, 12.5)
						if boundLink.Clicked() {
							p.selfSection = "boundaries"
							p.ensureBoundariesMetaLoaded(snap, svc)
						}

						refLbl := "刷新心流"
						if snap.loadingSelf {
							refLbl = "刷新中…"
						}
						refBtn := nsButton(c, ns, "ns-hero-refresh-flow", "refresh", refLbl, nsBtnGhost, true, snap.loadingSelf)
						if !snap.loadingSelf && refBtn.Clicked() {
							p.loadSelfChamber(snap.activeRealmID, svc)
						}
					})
				})
		})
}

func (p *Page) renderTwinSubTabsBar(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	isEnabled, isRunningNow bool,
	lastRunAt int64,
	lastRunTrigger, lastRunStatus string,
) {
	act := snap.selfState.Activity

	ui.Row(c.Key("ns-subtabs-bar")).
		FillWidth().
		BorderWidth(0, 0, 1, 0).
		BorderColor(ns.hairline).
		Margin(0, 0, 24, 0).
		AlignItems(ui.Center).
		Gap(16).
		Wrap().
		Children(func() {
			ui.Row(c).Gap(26).AlignItems(ui.Center).Shrink(0).Children(func() {
				for _, tab := range twinSubTabs {
					active := p.selfSection == tab.id
					btn := ui.ButtonBase(c.Key("ns-twin-subtab-" + tab.id)).
						Height(44).
						Padding(0, 2).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Role(ui.RoleTab).
						Label(tab.label).
						Shrink(0)
					fg := ns.inkMuted
					w := 480
					if active {
						fg = ns.ink
						w = 640
					} else if btn.Hovered() {
						fg = ns.ink
					}
					btn.Children(func() {
						ui.Text(c, tab.label).FontSize(13.5).FontWeight(w).TextColor(fg).SingleLine()
						if active {
							ui.Box(c).
								Absolute().
								Left(0).
								Right(0).
								Bottom(0).
								Height(2).
								Background(ns.ink)
						}
					})
					if btn.Clicked() {
						p.selfSection = tab.id
					}
				}
			})

			ui.Box(c).Grow(1)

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
				ui.Text(c, statusCaption).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine().Ellipsis("…")
			}
		})
}

// --- Sub-Tab 1: 心流与惦记 (1:1 Mindstream.tsx flow section) ---

func (p *Page) renderSelfFlowSection(
	c *ui.Context,
	pal theme.Palette,
	ns nsPalette,
	snap pageSnapshot,
	draftTopics, recentTopics, researchTopics []api.NoosphereSelfFlowTopic,
	isRunningNow bool,
	svc ui.Services,
) {
	if snap.selfFlowErr != "" && !snap.selfLoadedFlow {
		nsBanner(c, ns, "心流读取失败，请刷新重试。", "error")
		return
	}
	if !snap.selfLoadedFlow && !snap.selfLoadedSelf && snap.loadingSelf {
		ui.Text(c, "正在读取…").FontSize(12.5).TextColor(ns.inkMuted)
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

	ui.Column(c.Key("ns-flow-root")).FillWidth().Gap(18).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(c, ns, snap.selfActionErr, "error")
		}
		if snap.selfActionNotice != "" {
			nsBanner(c, ns, snap.selfActionNotice, "status")
		}
		if flow.TravelRunning {
			destHint := ""
			if strings.TrimSpace(flow.TravelDest) != "" {
				destHint = fmt.Sprintf("（%s）", flow.TravelDest)
			}
			nsBanner(c, ns, fmt.Sprintf("分身正在外头放风%s，稍后寄回一张 35mm 胶片明信片…", destHint), "status")
		}

		// Latest postcard highlight card
		if flow.LatestPostcard != nil {
			p.renderPostcardCard(c, ns, snap, *flow.LatestPostcard, flow.Revision, true, busy, selfData.Paused, svc)
		}

		// Latest dream highlight card
		if flow.LatestDream != nil {
			p.renderDreamCard(c, ns, snap, *flow.LatestDream, flow.Revision, true, busy, selfData.Paused, svc)
		}

		// 帮我惦记 capture box (when generation > 0)
		if selfData.Generation > 0 {
			p.renderFlowCaptureBox(c, pal, ns, snap, busy, svc)
		}

		// 2-Column Editorial Split (1.65fr main streams | 1fr 04 已经放下 archive rail)
		ui.Row(c.Key("ns-flow-grid")).
			FillWidth().
			AlignItems(ui.Start).
			Children(func() {
				// Main column: 想和你聊聊 -> 最近在想 -> 正在探索 (exact Mindstream.tsx order: renderSection(2), renderSection(0), renderSection(1))
				ui.Column(c).
					Grow(1.65).
					MinWidth(0).
					Padding(0, 32, 0, 0).
					Gap(28).
					Children(func() {
						p.renderFlowTopicStream(c, ns, snap, "draft", "想和你聊聊", "已准备好简短草稿", "没有未发草稿。", draftTopics, allRuns, isRunningNow, busy, true, svc)
						p.renderFlowTopicStream(c, ns, snap, "recent", "最近在想", "持续观察与校准中", "还没有待复看的想法。", recentTopics, allRuns, isRunningNow, busy, false, svc)
						p.renderFlowTopicStream(c, ns, snap, "research", "正在探索", "已授权课题研究 · 成品归档于私人书房", "目前没有研究课题。", researchTopics, allRuns, isRunningNow, busy, false, svc)
					})

				// Side rail: 04 已经放下
				ui.Column(c.Key("ns-flow-archive-rail")).
					Grow(1).
					MinWidth(250).
					Padding(4, 0, 0, 28).
					BorderWidth(0, 0, 0, 1).
					BorderColor(ns.hairline).
					Gap(14).
					Children(func() {
						ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
							ui.Text(c, "04").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
							ui.Text(c, fmt.Sprintf("已经放下 · %d", len(flow.Released))).FontSize(17).FontWeight(620).TextColor(ns.ink).SingleLine()
						})
						ui.Text(c, "近 30 天的普通话题。重拾将新建惦记，不恢复旧笔记或研究授权。").
							FontSize(12.5).LineHeight(1.55).TextColor(ns.inkMuted)

						if len(flow.Released) == 0 {
							ui.Box(c).
								FillWidth().
								Padding(16, 0).
								BorderWidth(1, 0, 0, 0).
								BorderColor(ns.hairlineSoft).
								Children(func() {
									ui.Text(c, "近期没有放下的话题。").FontSize(13).TextColor(ns.inkSoft)
								})
						} else {
							ui.Column(c).FillWidth().Children(func() {
								for _, rel := range flow.Released {
									rel := rel
									ui.Row(c.Key("ns-rel-"+rel.ID)).
										FillWidth().
										Padding(13, 0).
										Gap(12).
										BorderWidth(1, 0, 0, 0).
										BorderColor(ns.hairlineSoft).
										AlignItems(ui.Start).
										Children(func() {
											ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
												ui.Text(c, rel.Title).FontSize(13.5).FontWeight(560).TextColor(ns.ink).LineHeight(1.45)
												scope := strings.TrimSpace(rel.Realm)
												if scope == "" {
													scope = "全局"
												}
												kind := "主动放下"
												if rel.Faded {
													kind = "自然淡出"
												}
												meta := fmt.Sprintf("%s · %s · %s", scope, kind, formatSelfDateTime(rel.At))
												ui.Text(c, meta).Font("monospace").FontSize(11).TextColor(ns.inkSoft).LineHeight(1.45)
											})
											reopenBtn := nsButton(c, ns, "ns-reopen-"+rel.ID, "", "重新惦记", nsBtnNeutral, true, busy)
											if !busy && reopenBtn.Clicked() {
												p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
													"action":   "reopen",
													"topic_id": rel.ID,
													"revision": flow.Revision,
												}, "已安排复看。", svc)
											}
										})
								}
							})
						}
					})
			})
	})
}

func (p *Page) renderFlowCaptureBox(c *ui.Context, pal theme.Palette, ns nsPalette, snap pageSnapshot, busy bool, svc ui.Services) {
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

	submitRemember := func() {
		txt := strings.TrimSpace(p.flowTopicBuf)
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
		p.dispatchSelfAction(payload, toast, snap.activeRealmID, true, svc)
	}

	ui.Column(c.Key("ns-flow-capture-box")).
		FillWidth().
		Padding(16, 18).
		Radius(4).
		Background(ns.subtle).
		Border(1, ns.hairline).
		Gap(12).
		Children(func() {
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Text(c, "帮我惦记").FontSize(12).FontWeight(620).TextColor(ns.ink)
				inp := nsInput(c, ns, "ns-flow-topic-input", &p.flowTopicBuf, "下次想再看什么？")
				inp.FillWidth()
				if inp.Submitted() {
					submitRemember()
				}
				ui.Text(c, "复看机会，非硬性闹钟；可随时在下方升格为研究课题。").FontSize(12).TextColor(ns.inkMuted)
			})

			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.End).Wrap().Children(func() {
				if len(authRealms) > 0 {
					ui.Column(c).Width(200).Gap(5).Children(func() {
						ui.Text(c, "话题归属").FontSize(12).FontWeight(600).TextColor(ns.ink)
						sel := nsSelectBtn(c, ns, "ns-flow-realm-sel", "话题归属", realmLabel, busy || selfData.Stale)
						if !busy && !selfData.Stale {
							sel.PopoverMenuButton(func(m *ui.Menu) {
								if m.Item("全局识海").Radio(p.flowRealmBuf == "").Chosen() {
									p.flowRealmBuf = ""
								}
								for _, rid := range authRealms {
									id := rid
									name := selfData.Sources[id]
									if m.Item(name).Radio(p.flowRealmBuf == id).Chosen() {
										p.flowRealmBuf = id
									}
								}
							}, popoverMenuOpts(pal))
						}
					})
				}

				ui.Column(c).Width(210).Gap(5).Children(func() {
					ui.Text(c, "推进时机").FontSize(12).FontWeight(600).TextColor(ns.ink)
					sel := nsSelectBtn(c, ns, "ns-flow-hours-sel", "推进时机", hoursLabel, busy)
					if !busy {
						sel.PopoverMenuButton(func(m *ui.Menu) {
							for _, opt := range hoursOpts {
								v := opt.val
								if m.Item(opt.label).Radio(p.flowHoursBuf == v).Chosen() {
									p.flowHoursBuf = v
								}
							}
						}, popoverMenuOpts(pal))
					}
				})

				btnLbl := "记下"
				if p.flowHoursBuf == "0" {
					btnLbl = "立即交办"
				}
				canSubmit := !busy && strings.TrimSpace(p.flowTopicBuf) != ""
				subBtn := nsButton(c, ns, "ns-flow-remember-submit", "", btnLbl, nsBtnPrimary, false, !canSubmit)
				if canSubmit && subBtn.Clicked() {
					submitRemember()
				}

				if len(flow.Topics) > 0 || len(flow.Released) > 0 {
					running := act != nil && act.Running
					if p.flowClearConfirm {
						confirmBtn := nsButton(c, ns, "ns-flow-clear-confirm", "", "确认清空旧想法", nsBtnDanger, true, busy || running)
						if !busy && !running && confirmBtn.Clicked() {
							p.flowClearConfirm = false
							p.dispatchSelfAction(map[string]any{
								"action":   "clear_topics",
								"revision": selfData.Revision,
							}, "已清空旧想法并重置对话上下文", snap.activeRealmID, false, svc)
						}
						cancelBtn := nsButton(c, ns, "ns-flow-clear-cancel", "", "取消", nsBtnGhost, true, false)
						if cancelBtn.Clicked() {
							p.flowClearConfirm = false
						}
					} else {
						clrBtn := nsButton(c, ns, "ns-flow-clear-topics", "", "清空想法重置", nsBtnGhost, true, busy || running)
						clrBtn.Tooltip("清空所有活跃与归档想法，并重置分身对话上下文（保留你已收藏的书房成果）")
						if !busy && !running && clrBtn.Clicked() {
							p.flowClearConfirm = true
						}
					}
				}
			})
		})
}

func (p *Page) renderFlowTopicStream(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	sectionKey, title, subtitle, emptyText string,
	items []api.NoosphereSelfFlowTopic,
	allRuns []api.NoosphereSelfRunRecord,
	isRunningNow, busy, isFirst bool,
	svc ui.Services,
) {
	selfData := snap.selfState
	flow := snap.selfFlow
	act := selfData.Activity

	sec := ui.Column(c.Key("ns-stream-" + sectionKey)).FillWidth().Gap(12)
	if !isFirst {
		sec.Padding(22, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(ns.hairline)
	} else {
		sec.Padding(4, 0, 0, 0)
	}

	sec.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(12).Wrap().Children(func() {
			ui.Text(c, fmt.Sprintf("%s · %d", title, len(items))).FontSize(17.5).FontWeight(630).TextColor(ns.ink).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, subtitle).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
		})

		if len(items) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(16, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ns.hairlineSoft).
				Children(func() {
					ui.Text(c, emptyText).FontSize(13).TextColor(ns.inkSoft)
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
			ui.Row(c.Key("ns-entry-"+t.ID)).
				FillWidth().
				Padding(18, 0).
				Gap(14).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ns.hairline).
				AlignItems(ui.Start).
				Children(func() {
					ui.Box(c).Width(28).Padding(3, 0, 0, 0).Shrink(0).Children(func() {
						ui.Text(c, fmt.Sprintf("%02d", idx+1)).Font("monospace").FontSize(12).FontWeight(550).TextColor(ns.gold).SingleLine()
					})

					ui.Column(c).Grow(1).MinWidth(0).Gap(10).Children(func() {
						// Top meta row: pills + checked_at
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
							nsPill(c, ns, realmLabel, nsPillCobalt, false)
							srcTone := nsPillDefault
							if t.Research || t.Draft != "" {
								srcTone = nsPillGold
							}
							nsPill(c, ns, sourceLabel, srcTone, false)
							if topicRunning {
								nsPill(c, ns, "思考中…", nsPillGold, false)
							} else if latestRun != nil {
								rt := nsPillDefault
								if latestRun.State == "failed" || latestRun.State == "uncertain" {
									rt = nsPillGold
								}
								lbl := selfRunStateLabel(latestRun.State)
								if latestDur != "" {
									lbl += " · " + latestDur
								}
								nsPill(c, ns, lbl, rt, false)
							}
							if linkedBook != nil {
								bookLink := nsGoldLink(c, ns, "ns-topic-book-"+t.ID, "书房成果："+linkedBook.Status, true, 12)
								if bookLink.Clicked() {
									p.openBookInStudy(linkedBook.ID, snap, svc)
								}
							} else if latestRun != nil && latestRun.State == "completed" && latestRun.BookID == "" {
								ui.Text(c, "本轮未写入书房").Font("monospace").FontSize(11).TextColor(ns.inkSoft).SingleLine()
							}
							ui.Box(c).Grow(1)
							if t.CheckedAt > 0 {
								ui.Text(c, formatSelfDateTime(t.CheckedAt)).Font("monospace").FontSize(11).TextColor(ns.inkSoft).SingleLine()
							}
						})

						// Title row (with optional 交办中 pill)
						ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
							if t.Urgent {
								nsPill(c, ns, "交办中", nsPillGold, false)
							}
							ui.Text(c, t.Title).FontSize(16.5).FontWeight(630).LineHeight(1.4).TextColor(ns.ink)
						})

						// Deliverables badges
						if len(t.Deliverables) > 0 {
							ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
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
									nsPill(c, ns, kindLbl+" · "+d.Label, nsPillGold, false)
								}
							})
						}

						// Unsent draft callout
						if strings.TrimSpace(t.Draft) != "" {
							nsCallout(c, ns, "未发送草稿", "未发送："+t.Draft, false)
						}

						// 暂时判断 / 待核实 KV grid
						if hideLongStudyNote {
							if strings.TrimSpace(t.Question) != "" {
								nsKVBox(c, ns, "待核实："+t.Question)
							}
						} else if strings.TrimSpace(t.Note) != "" || strings.TrimSpace(t.Question) != "" {
							ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
								if strings.TrimSpace(t.Note) != "" {
									ui.Box(c).Grow(1).MinWidth(0).Children(func() {
										nsKVBox(c, ns, "暂时判断："+t.Note)
									})
								}
								if strings.TrimSpace(t.Question) != "" {
									ui.Box(c).Grow(1).MinWidth(0).Children(func() {
										nsKVBox(c, ns, "待核实："+t.Question)
									})
								}
							})
						}

						// Inline ResearchTopic (when study enabled and topic has no signal_ref)
						if act != nil && act.Study && selfTopic != nil && selfTopic.SignalRef == "" {
							canEnableAgent := act.Enabled && !selfData.Paused && act.DailyLimit >= 2
							p.renderResearchTopic(c, ns, *selfTopic, selfData.Revision, canEnableAgent, busy || (selfData.Paused && !selfTopic.Research), snap.activeRealmID, svc)
						}

						// Inline TopicFeedback disclosure
						if selfTopic != nil {
							p.renderTopicFeedback(c, ns, "flow-"+t.ID, *selfTopic, "", selfData.Revision, busy, snap.activeRealmID, svc)
						}

						// Collapsible Execution History & Origin disclosure
						discLabel := "为什么想到这个？"
						if len(topicRuns) > 0 {
							discLabel = fmt.Sprintf("执行记录与来源（%d 次）", len(topicRuns))
						}
						runsOpen := p.flowRunsOpen[t.ID]
						p.renderDisclosure(c, ns, "ns-runs-disc-"+t.ID, discLabel, runsOpen, func(next bool) {
							p.flowRunsOpen[t.ID] = next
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
							ui.Text(c, originTxt).FontSize(12.5).TextColor(ns.inkMuted).LineHeight(1.55)
							if strings.TrimSpace(t.Basis) != "" {
								ui.Text(c, "依据："+t.Basis).FontSize(12.5).TextColor(ns.inkMuted).LineHeight(1.55)
							}
							if strings.TrimSpace(t.Previous) != "" {
								ui.Text(c, "原判断："+t.Previous).FontSize(12.5).TextColor(ns.inkMuted).LineHeight(1.55)
							}
							if len(topicRuns) > 0 {
								ui.Column(c).
									FillWidth().
									Margin(4, 0, 0, 0).
									Padding(6, 0, 0, 0).
									BorderWidth(1, 0, 0, 0).
									BorderColor(ns.hairline).
									Gap(6).
									Children(func() {
										limit := min(5, len(topicRuns))
										for _, run := range topicRuns[:limit] {
											run := run
											dur := formatSelfDuration(run.StartedAt, run.FinishedAt)
											ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
												ui.Text(c, formatSelfDateTime(run.StartedAt)).Font("monospace").FontSize(11).TextColor(ns.inkSoft).SingleLine()
												if run.Trigger != "" {
													nsPill(c, ns, run.Trigger, nsPillDefault, false)
												}
												stTone := nsPillDefault
												if run.State == "running" || run.State == "failed" {
													stTone = nsPillGold
												}
												stTxt := selfRunStateLabel(run.State)
												if dur != "" {
													stTxt += " · " + dur
												}
												nsPill(c, ns, stTxt, stTone, false)
												if run.BookID != "" {
													bl := nsGoldLink(c, ns, "ns-run-book-"+run.ID, "看书房成果", true, 11.5)
													if bl.Clicked() {
														p.openBookInStudy(run.BookID, snap, svc)
													}
												}
												if run.Summary != "" {
													ui.Text(c, run.Summary).FontSize(12).TextColor(ns.inkMuted)
												}
											})
										}
									})
							}
						})

						// Footer row: clock + due time + actions
						ui.Row(c).FillWidth().Padding(4, 0, 0, 0).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
							ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
								if ic := theme.Icon("clock"); ic != nil {
									ui.Icon(c, ic).FontSize(12).TextColor(ns.inkSoft).Shrink(0)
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
								ui.Text(c, dueTxt).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
							})

							ui.Box(c).Grow(1)

							ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								if linkedBook != nil {
									btn := nsButton(c, ns, "ns-goto-book-"+t.ID, "", "去书房看成果", nsBtnNeutral, true, false)
									if btn.Clicked() {
										p.openBookInStudy(linkedBook.ID, snap, svc)
									}
								}
								if t.Contacted {
									chatBtn := nsButton(c, ns, "ns-chat-topic-"+t.ID, "", "接着聊", nsBtnPrimary, true, false)
									if chatBtn.Clicked() {
										p.openSelfInbox(t.ID, t.Title, svc)
									}
								}
								revBtn := nsButton(c, ns, "ns-revisit-"+t.ID, "", "继续思考", nsBtnNeutral, true, busy)
								if !busy && revBtn.Clicked() {
									p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
										"action":   "revisit",
										"topic_id": t.ID,
										"revision": flow.Revision,
									}, "已安排复看。", svc)
								}
								snzBtn := nsButton(c, ns, "ns-snooze-"+t.ID, "", "搁置一天", nsBtnGhost, true, busy)
								if !busy && snzBtn.Clicked() {
									p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
										"action":   "snooze",
										"topic_id": t.ID,
										"hours":    24,
										"revision": flow.Revision,
									}, "已搁置一天。", svc)
								}
								relBtn := nsButton(c, ns, "ns-release-"+t.ID, "", "放下", nsBtnGhost, true, busy)
								if !busy && relBtn.Clicked() {
									p.dispatchSelfFlowAction(snap.activeRealmID, map[string]any{
										"action":   "release",
										"topic_id": t.ID,
										"revision": flow.Revision,
									}, "已放下话题。", svc)
								}
							})
						})
					})
				})
		}
	})
}

func (p *Page) renderDisclosure(c *ui.Context, ns nsPalette, key, summary string, open bool, onToggle func(bool), bodyFn func()) {
	ui.Column(c.Key(key)).
		FillWidth().
		BorderWidth(1, 0, 0, 0).
		BorderColor(ns.hairlineSoft).
		Children(func() {
			ui.Row(c).FillWidth().Children(func() {
				btn := ui.ButtonBase(c.Key(key+"-sum")).
					Padding(7, 0).
					Gap(6).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Role(ui.RoleButton).
					Label(summary).
					Shrink(0)
				fg := ns.inkMuted
				if btn.Hovered() {
					fg = ns.ink
				}
				btn.Children(func() {
					ui.Text(c, summary).FontSize(12).FontWeight(560).TextColor(fg).SingleLine()
					iconName := "chevron-down"
					if open {
						iconName = "chevron-up"
					}
					if ic := theme.Icon(iconName); ic != nil {
						ui.Icon(c, ic).FontSize(13).TextColor(ns.inkSoft).Shrink(0)
					}
				})
				if btn.Clicked() && onToggle != nil {
					onToggle(!open)
				}
			})
			if open && bodyFn != nil {
				ui.Column(c).
					FillWidth().
					Padding(6, 0, 10, 14).
					BorderWidth(0, 0, 0, 1).
					BorderColor(ns.hairline).
					Gap(7).
					Children(bodyFn)
			}
		})
}

// --- Async Mutations, Polling & Legacy Cross-Tab Helpers ---

func (p *Page) syncSelfPolling(active bool, realmID string, svc ui.Services) {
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
				p.loadSelfChamber(realmID, svc)
			}
		}
	}()
}

func (p *Page) dispatchSelfAction(payload map[string]any, toastMsg, realmID string, clearForm bool, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	actName, _ := payload["action"].(string)
	p.mu.Lock()
	p.busyAction = "self:" + actName
	p.selfActionErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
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
			p.loadSelfChamber(realmID, svc)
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
			p.loadOverview(realmID, svc)
		}
		p.notifyUI(svc)
	}()
}

func (p *Page) dispatchSelfFlowAction(realmID string, payload map[string]any, notice string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	actName, _ := payload["action"].(string)
	p.mu.Lock()
	p.busyAction = "flow:" + actName
	p.selfActionErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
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
			p.loadSelfChamber(realmID, svc)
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
		p.notifyUI(svc)
	}()
}

func (p *Page) openBookInStudy(bookID string, snap pageSnapshot, svc ui.Services) {
	p.studySelectedID = bookID
	p.studyConfirmDelID = ""
	p.studyTryInput = ""
	p.mu.Lock()
	p.selfStudyTryResult = ""
	p.selfStudyTryErr = ""
	p.mu.Unlock()
	p.selfSection = "study"
	p.ensureStudyArtifactLoaded(bookID, snap, svc)
}

// --- Shared Decision / Briefing / Nightly-Dreamer Helpers (used by council.go & pulse.go) ---

func (p *Page) createDecision(req api.NoosphereCreateDecisionRequest, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.decisions.Items = append([]api.NoosphereDecisionRecord{dec}, p.decisions.Items...)
		p.clearDecisionForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已记录新决策并设定回访提醒", state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadCouncil(req.RealmID, svc)
	}()
}

func (p *Page) calibrateDecision(id, outcome, lesson, realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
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
		p.loadCouncil(realmID, svc)
	}()
}

func (p *Page) generateBriefing(req api.NoosphereGenerateBriefingRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "briefing"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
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
		p.notifyUI(svc)
	}()
}

func (p *Page) runDream(realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "dream"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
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
		p.notifyUI(svc)
	}()
}
