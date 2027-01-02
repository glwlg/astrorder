package chat

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

// [CHAT-P1-18] In-session transcript search (Ctrl+F / TranscriptFindBar).

type transcriptFindHit struct {
	RowIndex        int
	RowKey          string
	MessageID       string
	TimelineID      string
	OccurrenceIndex int
	Snippet         string
}

func countSubstrOccurrences(haystack, needle string, caseSensitive bool) int {
	if haystack == "" || needle == "" {
		return 0
	}
	src := haystack
	q := needle
	if !caseSensitive {
		src = strings.ToLower(src)
		q = strings.ToLower(q)
	}
	count := 0
	off := 0
	for {
		idx := strings.Index(src[off:], q)
		if idx < 0 {
			break
		}
		count++
		off += idx + len(q)
	}
	return count
}

func extractFindSnippet(haystack, needle string, occIdx int, caseSensitive bool) string {
	if haystack == "" || needle == "" {
		return ""
	}
	src := haystack
	q := needle
	if !caseSensitive {
		src = strings.ToLower(src)
		q = strings.ToLower(q)
	}
	off := 0
	foundByte := -1
	for i := 0; i <= occIdx; i++ {
		idx := strings.Index(src[off:], q)
		if idx < 0 {
			break
		}
		foundByte = off + idx
		off = foundByte + len(q)
	}
	if foundByte < 0 {
		return truncateRunesEllipsis(strings.ReplaceAll(haystack, "\n", " "), 80)
	}
	// Map byte bounds safely back onto rune slices so multi-byte UTF-8 Chinese text is never split.
	prefixRunes := []rune(haystack[:foundByte])
	matchRunes := []rune(haystack[foundByte : foundByte+len(needle)])
	suffixRunes := []rune(haystack[foundByte+len(needle):])

	var sb strings.Builder
	if len(prefixRunes) > 20 {
		sb.WriteString("…")
		prefixRunes = prefixRunes[len(prefixRunes)-20:]
	}
	sb.WriteString(string(prefixRunes))
	sb.WriteString("【")
	sb.WriteString(string(matchRunes))
	sb.WriteString("】")
	if len(suffixRunes) > 36 {
		suffixRunes = suffixRunes[:36]
		sb.WriteString(string(suffixRunes))
		sb.WriteString("…")
	} else {
		sb.WriteString(string(suffixRunes))
	}
	return strings.ReplaceAll(sb.String(), "\n", " ")
}

func searchableTextForRow(row *streamRow) string {
	if row == nil {
		return ""
	}
	switch row.kind {
	case rowUser, rowAssistant, rowCompaction, rowHandoff, rowSystem:
		var parts []string
		if t := strings.TrimSpace(row.msg.EffectiveText()); t != "" {
			parts = append(parts, t)
		}
		if t := strings.TrimSpace(row.msg.Thinking); t != "" {
			parts = append(parts, t)
		}
		if t := strings.TrimSpace(row.msg.Reasoning); t != "" {
			parts = append(parts, t)
		}
		for _, st := range row.steps {
			if st.Title != "" {
				parts = append(parts, st.Title)
			}
			if st.Detail != "" {
				parts = append(parts, st.Detail)
			}
			if st.Command != "" {
				parts = append(parts, st.Command)
			}
		}
		return strings.Join(parts, "\n")
	case rowProcessOnly:
		var parts []string
		for _, st := range row.steps {
			if st.Title != "" {
				parts = append(parts, st.Title)
			}
			if st.Detail != "" {
				parts = append(parts, st.Detail)
			}
			if st.Command != "" {
				parts = append(parts, st.Command)
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func collectTranscriptFindHits(rows []streamRow, query string, caseSensitive bool) []transcriptFindHit {
	needle := strings.TrimSpace(query)
	if needle == "" {
		return nil
	}
	var hits []transcriptFindHit
	for i := range rows {
		row := &rows[i]
		hay := searchableTextForRow(row)
		if hay == "" {
			continue
		}
		n := countSubstrOccurrences(hay, needle, caseSensitive)
		for occ := 0; occ < n; occ++ {
			hits = append(hits, transcriptFindHit{
				RowIndex:        i,
				RowKey:          row.key,
				MessageID:       row.msg.ID,
				TimelineID:      row.timelineID,
				OccurrenceIndex: occ,
				Snippet:         extractFindSnippet(hay, needle, occ, caseSensitive),
			})
		}
	}
	return hits
}

func (v *View) openTranscriptFind() {
	if v == nil {
		return
	}
	v.findOpen = true
	v.findFocusPending.Store(true)
	v.streamRev.Bump()
	v.localRev.Bump()
}

func (v *View) closeTranscriptFind() {
	if v == nil || !v.findOpen {
		return
	}
	v.findOpen = false
	v.findActiveIdx = 0
	v.findMatches = nil
	v.streamRev.Bump()
	v.localRev.Bump()
}

func (v *View) ensureFindMatches(snap *viewSnapshot) ([]transcriptFindHit, int) {
	if !v.findOpen {
		return nil, -1
	}
	query := v.findQuerySig.Peek()
	rows := v.buildStreamRows(snap)
	if v.findMatchesVer != snap.Version ||
		v.findMatchesSess != snap.SessionKey ||
		v.findMatchesQuery != query ||
		v.findMatchesCase != v.findCaseSensitive {
		v.findMatchesVer = snap.Version
		v.findMatchesSess = snap.SessionKey
		v.findMatchesQuery = query
		v.findMatchesCase = v.findCaseSensitive
		v.findMatches = collectTranscriptFindHits(rows, query, v.findCaseSensitive)
		if len(v.findMatches) == 0 {
			v.findActiveIdx = 0
		} else if v.findActiveIdx >= len(v.findMatches) || v.findActiveIdx < 0 {
			v.findActiveIdx = 0
		}
	}
	if len(v.findMatches) == 0 {
		return nil, -1
	}
	if v.findActiveIdx < 0 || v.findActiveIdx >= len(v.findMatches) {
		v.findActiveIdx = 0
	}
	return v.findMatches, v.findActiveIdx
}

func (v *View) jumpToFindHit(delta int) {
	snap := v.snapshotPtr()
	hits, idx := v.ensureFindMatches(snap)
	if len(hits) == 0 {
		return
	}
	next := (idx + delta) % len(hits)
	if next < 0 {
		next += len(hits)
	}
	v.findActiveIdx = next
	hit := hits[next]

	// Auto-expand collapsed timeline or long message so the matched content is visible.
	if hit.TimelineID != "" {
		v.expandedTimelines[hit.TimelineID] = true
		delete(v.collapsedTimeline, hit.TimelineID)
	}
	if hit.MessageID != "" {
		v.expandedLongMsgs[hit.MessageID] = true
	}
	v.scrollStreamToRow(hit.RowIndex, style.Center)
	v.streamRev.Bump()
}

// rowFindHighlightInfo returns match statistics for rowKey when TranscriptFindBar is open.
func (v *View) rowFindHighlightInfo(snap *viewSnapshot, rowKey string) (totalInRow int, isActive bool, activeOrdinal int, activeSnippet string) {
	if !v.findOpen || rowKey == "" {
		return 0, false, 0, ""
	}
	hits, activeIdx := v.ensureFindMatches(snap)
	if len(hits) == 0 {
		return 0, false, 0, ""
	}
	for i, h := range hits {
		if h.RowKey == rowKey {
			totalInRow++
			if i == activeIdx {
				isActive = true
				activeOrdinal = i + 1
				activeSnippet = h.Snippet
			}
		}
	}
	return totalInRow, isActive, activeOrdinal, activeSnippet
}

// renderTranscriptFindBarHost mounts the sticky lightweight TranscriptFindBar at top of
// the stream lane (Ctrl+F / header search button, CHAT-P1-18).
func (v *View) renderTranscriptFindBarHost(c *ui.Context) {
	ui.Show(func() bool {
		_ = v.streamRev.Get()
		_ = v.localRev.Get()
		_ = v.store.NoosphereSig().Get()
		return v.findOpen && !v.snapshotPtr().ChatHomeActive
	}, func() {
		ap := theme.Adaptive()
		ui.Row().Key("transcript-find-bar-outer").
			Style(
				style.Width(style.Percent(100)),
				style.Justify(style.Center),
				style.Padding(6, 16, 4, 16),
				style.Background(theme.ColorCanvasBg),
				style.NoShrink(true),
			).
			Children(func() {
				bar := ui.Row().Key("transcript-find-bar").
					Style(
						style.Width(style.Percent(100)),
						style.MaxWidth(min(theme.MaxReadingWidth, 680)),
						style.Height(38),
						style.Padding(0, 10),
						style.Gap(6),
						style.Align(style.Center),
						style.Radius(10),
						style.Background(ap.CardBg),
						style.BorderWidth(1),
						style.BorderColor(ap.BorderStrong),
						style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: -2, Color: style.RGBA(0, 0, 0, 0.14)}),
					).
					Label("会话内搜索栏")

				bar.Children(func() {
					svgIcon("search", 14, ap.Muted)

					in := ui.TextInput(v.findQuerySig).
						Placeholder("搜索当前会话内容… (Enter 下一条 · Shift+Enter 上一条 · Esc 关闭)").
						OnChange(func() {
							v.findActiveIdx = 0
							v.streamRev.Bump()
							// Scroll immediately to first hit when typing a matching query.
							snap := v.snapshotPtr()
							if hits, idx := v.ensureFindMatches(snap); len(hits) > 0 && idx >= 0 {
								v.scrollStreamToRow(hits[idx].RowIndex, style.Center)
							}
						}).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								v.closeTranscriptFind()
								return true
							}
							if k.Key == ui.KeyEnter {
								if k.Mods&ui.Shift != 0 {
									v.jumpToFindHit(-1)
								} else {
									v.jumpToFindHit(1)
								}
								return true
							}
							return false
						})
					in.Key("transcript-find-input").
						Style(style.Grow(1), style.MinWidth(120), style.Height(28), style.FontSize(12.5))
					v.findInputEl = in

					ui.Effect(func() {
						v.streamRev.Track()
						if v.findFocusPending.Swap(false) && v.findInputEl != nil && v.findInputEl.Valid() {
							v.findInputEl.Focus()
						}
					})

					// Live match counter + Case-sensitive toggle + Prev/Next + Load Older + Close
					ui.Dynamic(func() {
						_ = v.findQuerySig.Get()
						_ = v.store.MessagesSig().Get()
						_ = v.store.ActiveSessionSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						v.streamRev.Track()
						snap := v.snapshotPtr()
						q := strings.TrimSpace(v.findQuerySig.Peek())
						hits, activeIdx := v.ensureFindMatches(snap)
						total := len(hits)

						if q != "" {
							countText := "无结果"
							countCol := p.Red
							if total > 0 {
								countText = fmt.Sprintf("当前第 %d / 共 %d 条", activeIdx+1, total)
								countCol = p.Muted
							}
							ui.Text(countText).
								Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(countCol), style.SingleLine(true), style.NoShrink(true))
						}

						// Case sensitive toggle ("Aa")
						csBg := style.Transparent
						csBd := p.Border
						csFg := p.Muted
						if v.findCaseSensitive {
							csBg = p.OrangeSoft
							csBd = p.Orange
							csFg = p.Orange
						}
						csBtn := ui.Row().Key("find-case-btn").
							Style(style.Height(24), style.Padding(0, 6), style.Align(style.Center), style.Radius(6), style.Background(csBg), style.BorderWidth(1), style.BorderColor(csBd), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Tooltip("区分大小写").
							Label("区分大小写")
						csBtn.Children(func() {
							ui.Text("Aa").Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(csFg), style.SingleLine(true))
						})
						csBtn.OnClick(func() {
							v.findCaseSensitive = !v.findCaseSensitive
							v.findActiveIdx = 0
							v.streamRev.Bump()
							if h, idx := v.ensureFindMatches(v.snapshotPtr()); len(h) > 0 && idx >= 0 {
								v.scrollStreamToRow(h[idx].RowIndex, style.Center)
							}
						})

						// Prev match button
						prevBtn := ui.Box().Key("find-prev-btn").
							Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Disabled(total == 0).
							Tooltip("上一条匹配 (Shift+Enter)").
							Label("上一条匹配")
						prevBtn.Children(func() { svgIcon("chevron-up", 13.5, p.Ink) })
						if total > 0 {
							prevBtn.OnClick(func() { v.jumpToFindHit(-1) })
						}

						// Next match button
						nextBtn := ui.Box().Key("find-next-btn").
							Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Disabled(total == 0).
							Tooltip("下一条匹配 (Enter)").
							Label("下一条匹配")
						nextBtn.Children(func() { svgIcon("chevron-down", 13.5, p.Ink) })
						if total > 0 {
							nextBtn.OnClick(func() { v.jumpToFindHit(1) })
						}

						// Optional "更早" button when older history cursor exists
						if snap.NextCursor != "" {
							v.metaMu.RLock()
							loadingOlder := v.loadingOlder
							v.metaMu.RUnlock()
							olderBtn := ui.Row().Key("find-load-older-btn").
								Style(style.Height(24), style.Padding(0, 7), style.Gap(3), style.Align(style.Center), style.Radius(6), style.Background(p.WellBg), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
								Disabled(loadingOlder).
								Tooltip("加载更早会话历史以扩大搜索范围").
								Label("加载更早历史")
							olderBtn.Children(func() {
								if loadingOlder {
									theme.LiveSpinner(p, 10)
								} else {
									svgIcon("clock", 11.5, p.Muted)
								}
								ui.Text("更早").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
							})
							if !loadingOlder {
								olderBtn.OnClick(func() {
									v.metaMu.Lock()
									v.loadingOlderCursor = ""
									v.metaMu.Unlock()
									v.loadOlderMessages(snap)
								})
							}
						}

						// Close button
						closeBtn := ui.Box().Key("find-close-btn").
							Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Tooltip("关闭搜索 (Esc)").
							Label("关闭会话搜索")
						closeBtn.Children(func() { svgIcon("x", 13, p.Muted) })
						closeBtn.OnClick(v.closeTranscriptFind)
					})
				})
			})
	})
}
