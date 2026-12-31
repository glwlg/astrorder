package chat

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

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

func (v *View) resolveMinimapActiveID(nodes []turnMinimapNode, totalRows int, atEnd bool, now time.Time) string {
	if len(nodes) == 0 {
		return ""
	}
	// Preserve clicked tick briefly while ListState.ScrollTo settles, and until user scrolls away.
	if v.minimapPinnedID != "" {
		if now.Sub(v.minimapPinnedAt) < turnMinimapPinSettleDelay {
			v.minimapPinnedScrollY = v.listScrollState.Y
			return v.minimapPinnedID
		}
		dy := v.listScrollState.Y - v.minimapPinnedScrollY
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
	if v.listScrollState.Y <= 2 {
		return nodes[0].ID
	}

	var anchorRow int
	if v.minimapVisFirst <= v.minimapVisLast && v.minimapVisLast < totalRows {
		// Exact 0.36 viewport anchor matching TurnMinimap.tsx:84.
		anchorRow = v.minimapVisFirst + int(float32(v.minimapVisLast-v.minimapVisFirst)*0.36)
	} else if v.listScrollState.MaxY > 1 && totalRows > 1 {
		ratio := v.listScrollState.Y / v.listScrollState.MaxY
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

// renderTurnMinimap renders the right-side semantic message quick-jump rail ("星轨时间轴"),
// allowing one-click jump to any user turn with hover preview tooltip and target highlight pulse.
func (v *View) renderTurnMinimap(c *ui.Context, p theme.Palette, snap *viewSnapshot, rows []streamRow, availW float32, atEnd bool, now time.Time) {
	if availW > 0 && availW < turnMinimapMinWidth {
		return
	}
	nodes := v.cachedTurnMinimapNodes(snap, rows)
	if len(nodes) < 2 {
		return
	}

	activeID := v.resolveMinimapActiveID(nodes, len(rows), atEnd, now)
	v.minimapActiveID = activeID

	tickRowH := float32(10)
	tickGap := float32(2)
	if len(nodes) > 26 {
		tickRowH = 8
		tickGap = 1
	}

	railShadow := ui.RGBA(30, 22, 50, 0.12)
	previewShadow := ui.RGBA(24, 16, 40, 0.24)
	if p.Dark {
		railShadow = ui.RGBA(0, 0, 0, 0.40)
		previewShadow = ui.RGBA(0, 0, 0, 0.48)
	}

	ui.Row(c.Key("turn-minimap-root")).
		Absolute().
		Top(12).
		Bottom(12).
		Right(10).
		AlignItems(ui.Center).
		Justify(ui.End).
		PassThrough().
		Role(ui.RoleNavigation).
		Label("我的消息导航").
		Children(func() {
			var hoveredNode *turnMinimapNode

			rail := ui.Column(c.Key("turn-minimap-rail")).
				Padding(8, 5).
				Gap(tickGap).
				Radius(999).
				AlignItems(ui.End).
				Shrink(0)
			if rail.Hovered() || v.minimapHoveredID != "" {
				rail.Background(p.CardBg).
					Border(1, p.Border).
					Shadow(0, 6, 20, 0, railShadow)
			}

			rail.Children(func() {
				for idx := range nodes {
					node := &nodes[idx]
					isActive := node.ID == activeID
					tick := ui.ButtonBase(c.Key("minimap-tick-"+node.ID)).
						Width(22).
						Height(tickRowH).
						AlignItems(ui.Center).
						Justify(ui.End).
						Cursor(ui.CursorPointer).
						Role(ui.RoleButton).
						Label(node.Label + "：" + node.Preview)

					isHovered := tick.Hovered()
					if isHovered {
						hoveredNode = node
					}

					barW := float32(14)
					barH := float32(3.5)
					barCol := p.Blue.Alpha(0.72)
					if isActive || isHovered {
						barW = 18
						barH = 4
						barCol = p.Blue
					}
					tick.Children(func() {
						bar := ui.Box(c).
							Width(barW).
							Height(barH).
							Radius(99).
							Background(barCol)
						if isActive {
							bar.Shadow(0, 0, 0, 2, p.Blue.Alpha(0.26))
						}
					})

					if tick.Clicked() {
						v.listScrollToEndPend = false
						v.listState.ScrollTo(node.RowIndex, ui.Center)
						v.minimapPinnedID = node.ID
						v.minimapPinnedAt = now
						v.minimapPinnedScrollY = v.listScrollState.Y
						v.minimapActiveID = node.ID
						v.minimapHighlightID = node.ID
						v.minimapHighlightUntil = now.Add(turnMinimapHighlightDur)
						c.After(turnMinimapHighlightDur)
					}
				}
			})

			if hoveredNode != nil {
				v.minimapHoveredID = hoveredNode.ID
			} else {
				v.minimapHoveredID = ""
			}

			if hoveredNode != nil {
				ui.Column(c.Key("turn-minimap-preview-wrap")).
					Absolute().
					Top(0).
					Bottom(0).
					Right(38).
					Justify(ui.Center).
					PassThrough().
					Children(func() {
						ui.Column(c.Key("turn-minimap-preview")).
							Width(244).
							Padding(10, 12).
							Gap(5).
							Radius(12).
							Background(p.CardBg).
							Border(1, p.Blue.Alpha(0.32)).
							Shadow(0, 14, 34, -8, previewShadow).
							PassThrough().
							Children(func() {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Box(c).Size(6, 6).Radius(3).Background(p.Blue).Shrink(0)
									ui.Text(c, hoveredNode.Label).FontSize(11).FontWeight(650).TextColor(p.Ink).SingleLine()
									ui.Box(c).Grow(1)
									if hoveredNode.Time != "" {
										ui.Text(c, hoveredNode.Time).Font("monospace").FontSize(10.5).TextColor(p.Muted).SingleLine()
									}
								})
								ui.Text(c, hoveredNode.Preview).FontSize(12).LineHeight(1.45).TextColor(p.Muted).Wrap()
							})
					})
			}
		})
}
