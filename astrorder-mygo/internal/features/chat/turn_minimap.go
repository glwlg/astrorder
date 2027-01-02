package chat

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

const (
	turnMinimapMaxNodes       = 42
	turnMinimapMinWidth       = 720
	turnMinimapHighlightDur   = 1300 * time.Millisecond
	turnMinimapPinSettleDelay = 450 * time.Millisecond
)

// turnMinimapNode represents one user-authored turn on the right-side quick-jump rail
// ("星轨时间轴", 1:1 with frontend/src/features/chat/TurnMinimap.tsx).
type turnMinimapNode struct {
	ID        string
	RowIndex  int
	TurnIndex int
	Label     string
	Preview   string
	Time      string
}

func cleanMinimapSnippet(raw string) string {
	s := raw
	// Replace fenced code blocks with [代码片段], matching TurnMinimap.tsx cleanSnippet.
	for {
		start := strings.Index(s, "```")
		if start < 0 {
			break
		}
		rest := s[start+3:]
		end := strings.Index(rest, "```")
		if end < 0 {
			s = s[:start] + " [代码片段]"
			break
		}
		s = s[:start] + " [代码片段] " + rest[end+3:]
	}
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		switch r {
		case '#', '>', '*', '`':
			continue
		case '\n', '\r', '\t', ' ':
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		default:
			b.WriteRune(r)
			lastSpace = false
		}
	}
	flat := strings.TrimSpace(b.String())
	if flat == "" {
		return "附件消息"
	}
	if utf8.RuneCountInString(flat) > 64 {
		runes := []rune(flat)
		return string(runes[:64]) + "…"
	}
	return flat
}

func buildTurnMinimapNodes(snap *viewSnapshot, rows []streamRow, v *View) []turnMinimapNode {
	if len(rows) == 0 {
		return nil
	}
	var all []turnMinimapNode
	for i := range rows {
		r := &rows[i]
		if r.kind != rowUser {
			continue
		}
		cached := v.resolveUserRowParsed(snap, r)
		if cached.parsed.IsCompaction || cached.parsed.IsModelNotice {
			continue
		}
		idx := len(all) + 1
		id := r.msg.ID
		if id == "" {
			id = r.key
		}
		previewSrc := cached.parsed.CleanText
		if previewSrc == "" {
			previewSrc = r.msg.EffectiveText()
		}
		all = append(all, turnMinimapNode{
			ID:        id,
			RowIndex:  i,
			TurnIndex: idx,
			Label:     fmt.Sprintf("我的消息 · #%d", idx),
			Preview:   cleanMinimapSnippet(previewSrc),
			Time:      cached.shortTime,
		})
	}
	if len(all) <= turnMinimapMaxNodes {
		return all
	}
	stride := (len(all) + turnMinimapMaxNodes - 1) / turnMinimapMaxNodes
	sampled := make([]turnMinimapNode, 0, turnMinimapMaxNodes+2)
	for idx, n := range all {
		if idx == 0 || idx == len(all)-1 || idx%stride == 0 {
			sampled = append(sampled, n)
		}
	}
	return sampled
}

func (v *View) cachedTurnMinimapNodes(snap *viewSnapshot, rows []streamRow) []turnMinimapNode {
	if v.minimapNodesSess == v.rowsSessionKey && v.minimapNodesVer == v.rowsVersion {
		return v.minimapNodes
	}
	v.minimapNodes = buildTurnMinimapNodes(snap, rows, v)
	v.minimapNodesSess = v.rowsSessionKey
	v.minimapNodesVer = v.rowsVersion
	return v.minimapNodes
}

func (v *View) resolveMinimapActiveID(nodes []turnMinimapNode, totalRows int, atEnd bool, now time.Time, scrollY, scrollMaxY float32) string {
	if len(nodes) == 0 {
		return ""
	}
	// Preserve clicked tick briefly while ListElement.ScrollTo settles, and until user scrolls away.
	if v.minimapPinnedID != "" {
		if now.Sub(v.minimapPinnedAt) < turnMinimapPinSettleDelay {
			v.minimapPinnedScrollY = scrollY
			return v.minimapPinnedID
		}
		dy := scrollY - v.minimapPinnedScrollY
		if dy < 0 {
			dy = -dy
		}
		if dy <= 16 {
			return v.minimapPinnedID
		}
		v.minimapPinnedID = ""
	}
	if atEnd {
		return nodes[len(nodes)-1].ID
	}
	if scrollY <= 2 {
		return nodes[0].ID
	}

	var anchorRow int
	if v.minimapVisFirst <= v.minimapVisLast && v.minimapVisLast < totalRows {
		// Exact 0.36 viewport anchor matching TurnMinimap.tsx:84.
		anchorRow = v.minimapVisFirst + int(float32(v.minimapVisLast-v.minimapVisFirst)*0.36)
	} else if scrollMaxY > 1 && totalRows > 1 {
		ratio := scrollY / scrollMaxY
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
		anchorRow = int(ratio * float32(totalRows-1))
	}

	// Highlight the last user message at or above the viewport anchor so reading a long
	// assistant reply keeps its triggering user message active.
	best := nodes[0].ID
	for _, n := range nodes {
		if n.RowIndex <= anchorRow {
			best = n.ID
		} else {
			break
		}
	}
	return best
}

// renderTurnMinimapHost mounts the reactive right-side semantic message quick-jump rail
// ("星轨时间轴", 1:1 TurnMinimap.tsx) alongside the virtualized chat ui.List.
func (v *View) renderTurnMinimapHost(c *ui.Context, list *ui.ListElement[*streamRowModel, string]) {
	railHoveredSig := ui.NewSignal(false).OwnedWrite()

	ui.Dynamic(func() {
		_ = v.streamRowsSig.Get()
		_ = v.store.DarkSig().Get()
		_ = v.store.SidecarSig().Get()
		_ = v.store.SidebarSig().Get()
		snap := v.snapshotPtr()
		lay := v.layoutMetrics(c, snap)
		if lay.AvailW > 0 && lay.AvailW < turnMinimapMinWidth {
			return
		}
		rows := v.cachedRows
		nodes := v.cachedTurnMinimapNodes(snap, rows)
		if len(nodes) < 2 {
			return
		}

		p := theme.For(snap.Dark)
		tickRowH := float32(10)
		tickGap := float32(2)
		if len(nodes) > 26 {
			tickRowH = 8
			tickGap = 1
		}

		railShadow := style.RGBA(30, 22, 50, 0.12)
		previewShadow := style.RGBA(24, 16, 40, 0.24)
		if p.Dark {
			railShadow = style.RGBA(0, 0, 0, 0.40)
			previewShadow = style.RGBA(0, 0, 0, 0.48)
		}

		activeMemo := ui.NewMemo(func() string {
			v.streamRev.Track()
			var sy, maxY float32
			if v.listScrollState != nil {
				sy = v.listScrollState.Y()
				maxY = v.listScrollState.MaxY()
			}
			if list != nil && list.Valid() {
				first, last := list.Visible()
				if first < last {
					v.minimapVisFirst = first
					v.minimapVisLast = last - 1
				}
			}
			now := c.Now()
			if now.IsZero() {
				now = time.Now()
			}
			atEnd := v.isStreamAtEnd(list)
			id := v.resolveMinimapActiveID(nodes, len(rows), atEnd, now, sy, maxY)
			v.minimapActiveID = id
			return id
		})

		ui.Row().Key("turn-minimap-root").
			Style(style.Position(style.Absolute), style.Top(12), style.Bottom(12), style.Right(10), style.Align(style.Center), style.Justify(style.End)).
			PassThrough(true).
			Role(ui.RoleNavigation).
			Label("我的消息导航").
			Children(func() {
				rail := ui.Column().Key("turn-minimap-rail").
					Style(
						style.Padding(8, 5),
						style.Gap(tickGap),
						style.Radius(999),
						style.Align(style.End),
						style.NoShrink(true),
						style.Dynamic(func() style.Attr {
							if railHoveredSig.Get() || v.minimapHoveredSig.Get() != "" {
								return style.Of(
									style.Background(p.CardBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
									style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: 0, Color: railShadow}),
								)
							}
							return style.Attr{}
						}),
					).
					OnHover(func(in bool) {
						railHoveredSig.Set(in)
					})

				rail.Children(func() {
					for idx := range nodes {
						node := nodes[idx]
						tick := ui.ButtonBase().Key("minimap-tick-"+node.ID).
							Style(style.Width(22), style.Height(tickRowH), style.Align(style.Center), style.Justify(style.End), style.Cursor(style.CursorPointer)).
							Role(ui.RoleButton).
							Label(node.Label + "：" + node.Preview).
							OnHover(func(in bool) {
								if in {
									v.minimapHoveredID = node.ID
									v.minimapHoveredSig.Set(node.ID)
								} else if v.minimapHoveredID == node.ID {
									v.minimapHoveredID = ""
									v.minimapHoveredSig.Set("")
								}
							})

						tick.Children(func() {
							ui.Box().Style(
								style.Radius(99),
								style.Dynamic(func() style.Attr {
									isActive := activeMemo.Get() == node.ID
									isHovered := v.minimapHoveredSig.Get() == node.ID
									barW := float32(14)
									barH := float32(3.5)
									barCol := p.Blue.Alpha(0.72)
									if isActive || isHovered {
										barW = 18
										barH = 4
										barCol = p.Blue
									}
									if isActive {
										return style.Of(
											style.Width(barW),
											style.Height(barH),
											style.Background(barCol),
											style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 2, Color: p.Blue.Alpha(0.26)}),
										)
									}
									return style.Of(style.Width(barW), style.Height(barH), style.Background(barCol))
								}),
							)
						})

						tick.OnClick(func() {
							clickNow := c.Now()
							if clickNow.IsZero() {
								clickNow = time.Now()
							}
							v.listScrollToEndPend = false
							if list != nil && list.Valid() {
								list.ScrollTo(node.RowIndex, style.Center)
							}
							v.minimapPinnedID = node.ID
							v.minimapPinnedAt = clickNow
							if v.listScrollState != nil {
								v.minimapPinnedScrollY = v.listScrollState.Y()
							}
							v.minimapActiveID = node.ID
							v.minimapHighlightID = node.ID
							v.minimapHighlightUntil = clickNow.Add(turnMinimapHighlightDur)
							v.minimapHighlightSig.Set(node.ID)
							if v.minimapHighlightStop != nil {
								v.minimapHighlightStop()
							}
							v.minimapHighlightStop = c.After(turnMinimapHighlightDur, func() {
								v.minimapHighlightID = ""
								v.minimapHighlightSig.Set("")
							})
							v.streamRev.Bump()
						})
					}
				})

				// Floating hover preview card (isolated in its own Dynamic so ticks never remount on hover)
				ui.Dynamic(func() {
					hovID := v.minimapHoveredSig.Get()
					if hovID == "" {
						return
					}
					var hoveredNode *turnMinimapNode
					for i := range nodes {
						if nodes[i].ID == hovID {
							hoveredNode = &nodes[i]
							break
						}
					}
					if hoveredNode == nil {
						return
					}
					ui.Column().Key("turn-minimap-preview-wrap").
						Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(38), style.Justify(style.Center)).
						PassThrough(true).
						Children(func() {
							ui.Column().Key("turn-minimap-preview").
								Style(style.Width(244), style.Padding(10, 12), style.Gap(5), style.Radius(12), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Blue.Alpha(0.32)), style.Shadow(style.BoxShadow{X: 0, Y: 14, Blur: 34, Spread: -8, Color: previewShadow})).
								PassThrough(true).
								Children(func() {
									ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
										ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(p.Blue), style.NoShrink(true))
										ui.Text(hoveredNode.Label).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
										ui.Box().Style(style.Grow(1))
										if hoveredNode.Time != "" {
											ui.Text(hoveredNode.Time).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
										}
									})
									ui.Text(hoveredNode.Preview).Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Muted))
								})
						})
				})
			})
	})
}
