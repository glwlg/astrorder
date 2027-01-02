package sidecar

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type textMatchRange struct {
	Start int // byte offset in content
	End   int // byte offset in content
	Line  int // 1-based line number
	Col   int // 0-based byte col in line
}

func computeTextMatches(content, query string, caseSensitive bool) []textMatchRange {
	return computeTextMatchesLimit(content, query, caseSensitive, 2000)
}

// computeTextMatchesLimit locates matches directly on the original UTF-8 content
// (using case-insensitive regexp on the original string when !caseSensitive) so
// byte offsets are always valid UTF-8 boundaries even for characters whose lowercase
// form changes byte length (e.g., Turkish 'İ' -> "i\u0307" or Kelvin 'K' -> "k").
// When maxMatches <= 0, all matches in content are returned (used for Replace All).
func computeTextMatchesLimit(content, query string, caseSensitive bool, maxMatches int) []textMatchRange {
	if query == "" || content == "" {
		return nil
	}

	// Precompute line start offsets for fast line/col resolution.
	lineStarts := []int{0}
	for i := 0; i < len(content); i++ {
		if content[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	findLineCol := func(off int) (int, int) {
		lo, hi := 0, len(lineStarts)-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if lineStarts[mid] <= off {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		return lo + 1, off - lineStarts[lo]
	}

	var out []textMatchRange
	if !caseSensitive {
		re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
		if err != nil {
			return nil
		}
		limit := maxMatches
		if limit <= 0 {
			limit = -1
		}
		locs := re.FindAllStringIndex(content, limit)
		out = make([]textMatchRange, 0, len(locs))
		for _, loc := range locs {
			line, col := findLineCol(loc[0])
			out = append(out, textMatchRange{
				Start: loc[0],
				End:   loc[1],
				Line:  line,
				Col:   col,
			})
		}
		return out
	}

	searchFrom := 0
	for (maxMatches <= 0 || len(out) < maxMatches) && searchFrom <= len(content)-len(query) {
		idx := strings.Index(content[searchFrom:], query)
		if idx < 0 {
			break
		}
		start := searchFrom + idx
		end := start + len(query)
		line, col := findLineCol(start)
		out = append(out, textMatchRange{
			Start: start,
			End:   end,
			Line:  line,
			Col:   col,
		})
		step := len(query)
		if step < 1 {
			step = 1
		}
		searchFrom = start + step
	}
	return out
}

func (p *Panel) syncDocFindMatches(pal theme.Palette, doc *openFileDoc, content string, isReadingMode bool) {
	if doc == nil {
		return
	}
	doc.ensureSignals()
	var bufVer uint64
	if doc.editorState != nil && doc.editorState.Buffer != nil {
		bufVer = doc.editorState.Buffer.Version()
	}
	open := doc.findOpen.Peek()
	query := doc.findQuery.Peek()
	caseSens := doc.findCaseSensitive.Peek()
	if !open || query == "" {
		if len(doc.findMatches) > 0 || doc.findLastQuery != "" {
			doc.findMatches = nil
			doc.findLastQuery = ""
			doc.findMatchIdx = 0
			if doc.editorState != nil {
				doc.editorState.Find("")
				doc.editorState.LineBackgrounds = nil
				doc.editorState.Refresh()
			}
			doc.bumpFindRev()
		}
		return
	}
	if doc.findLastQuery == query && doc.findLastCase == caseSens && doc.findLastVersion == bufVer {
		return
	}
	doc.findLastQuery = query
	doc.findLastCase = caseSens
	doc.findLastVersion = bufVer
	doc.findMatches = computeTextMatches(content, query, caseSens)
	if len(doc.findMatches) == 0 {
		doc.findMatchIdx = 0
		if doc.editorState != nil {
			doc.editorState.Find("")
			doc.editorState.LineBackgrounds = nil
			doc.editorState.Refresh()
		}
		doc.bumpFindRev()
		return
	}
	if doc.findMatchIdx >= len(doc.findMatches) {
		doc.findMatchIdx = 0
	}
	p.applyActiveFindHighlight(pal, doc, content, isReadingMode)
	doc.bumpFindRev()
}

func (p *Panel) applyActiveFindHighlight(pal theme.Palette, doc *openFileDoc, content string, isReadingMode bool) {
	if doc == nil || len(doc.findMatches) == 0 {
		return
	}
	doc.ensureSignals()
	if doc.findMatchIdx < 0 {
		doc.findMatchIdx = len(doc.findMatches) - 1
	}
	if doc.findMatchIdx >= len(doc.findMatches) {
		doc.findMatchIdx = 0
	}
	cur := doc.findMatches[doc.findMatchIdx]
	query := doc.findQuery.Peek()

	if !isReadingMode && doc.editorState != nil && doc.editorState.Buffer != nil {
		doc.editorState.Find(query)
		doc.editorState.Select(cur.Start, cur.End)
		doc.editorState.ScrollTo(cur.Line - 1)
		// Highlight all matching lines subtly, and active match line strongly.
		seenLines := make(map[int]bool, len(doc.findMatches))
		bgs := make([]editor.LineBackground, 0, min(len(doc.findMatches), 200))
		for _, m := range doc.findMatches {
			ln0 := m.Line - 1
			if seenLines[ln0] {
				continue
			}
			seenLines[ln0] = true
			col := pal.AmberSoft
			if ln0 == cur.Line-1 {
				col = pal.OrangeSoft
			}
			bgs = append(bgs, editor.LineBackground{First: ln0, Last: ln0, Color: col})
			if len(bgs) >= 200 {
				break
			}
		}
		doc.editorState.LineBackgrounds = bgs
		doc.editorState.Refresh()
	} else if isReadingMode && doc.previewScroll != nil {
		totalLines := strings.Count(content, "\n") + 1
		if maxY := doc.previewScroll.MaxY(); totalLines > 1 && maxY > 0 {
			ratio := float32(cur.Line-1) / float32(totalLines-1)
			doc.previewScroll.ScrollTo(0, ratio*maxY)
		}
	}
}

func (p *Panel) stepFindMatch(pal theme.Palette, doc *openFileDoc, content string, isReadingMode bool, delta int) {
	if doc == nil || len(doc.findMatches) == 0 {
		return
	}
	n := len(doc.findMatches)
	doc.findMatchIdx = (doc.findMatchIdx + delta%n + n) % n
	p.applyActiveFindHighlight(pal, doc, content, isReadingMode)
	doc.bumpFindRev()
}

func (p *Panel) replaceCurrentFindMatch(pal theme.Palette, doc *openFileDoc) {
	if doc == nil || doc.binary || doc.editorState == nil || doc.editorState.Buffer == nil || len(doc.findMatches) == 0 {
		return
	}
	if doc.findMatchIdx < 0 || doc.findMatchIdx >= len(doc.findMatches) {
		doc.findMatchIdx = 0
	}
	m := doc.findMatches[doc.findMatchIdx]
	doc.editorState.Buffer.Edit(editor.Edit{Start: m.Start, End: m.End, Text: doc.findReplaceText.Peek()})
	doc.findLastVersion = 0
	p.syncDocFindMatches(pal, doc, bufferContent(doc.editorState.Buffer), false)
}

func (p *Panel) replaceAllFindMatches(pal theme.Palette, doc *openFileDoc) int {
	if doc == nil || doc.binary || doc.editorState == nil || doc.editorState.Buffer == nil {
		return 0
	}
	doc.ensureSignals()
	query := doc.findQuery.Peek()
	if query == "" {
		return 0
	}
	content := bufferContent(doc.editorState.Buffer)
	matches := computeTextMatchesLimit(content, query, doc.findCaseSensitive.Peek(), 0)
	if len(matches) == 0 {
		return 0
	}
	rep := doc.findReplaceText.Peek()
	edits := make([]editor.Edit, len(matches))
	for i, m := range matches {
		edits[i] = editor.Edit{Start: m.Start, End: m.End, Text: rep}
	}
	doc.editorState.Buffer.Edit(edits...)
	doc.findLastVersion = 0
	p.syncDocFindMatches(pal, doc, bufferContent(doc.editorState.Buffer), false)
	return len(matches)
}

func (p *Panel) renderFileFindBar(doc *openFileDoc, filePath string) {
	doc.ensureSignals()
	isMD := !doc.binary && isMarkdownFile(filePath)
	isReadingMemo := ui.NewMemo(func() bool {
		return isMD && isReadingModeStr(doc.mdMode.Get())
	})

	wellBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).WellBg }
	borderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Border }
	cardBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }
	inkFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Ink }
	subtleFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Subtle }
	orangeBorderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Orange.Alpha(0.5) }

	ui.Column().
		Key("sidecar-file-find-bar-"+doc.path).
		Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(5), style.Background(wellBgFn), style.BorderColor(borderFn), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Find row (persistent TextInputBase so typing never loses focus)
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Show(func() bool { return !isReadingMemo.Get() }, func() {
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						repOpen := doc.findReplaceOpen.Get()
						repToggle := iconKeycapSized(pal, "chevron-right", "展开替换", "切换查找并替换", false, 24)
						if repOpen {
							repToggle = iconKeycapSized(pal, "chevron-down", "收起替换", "收起替换栏", true, 24)
						}
						repToggle.OnClick(func() {
							doc.findReplaceOpen.Set(!doc.findReplaceOpen.Peek())
						})
					})
				})

				ui.Row().
					Style(style.Grow(1), style.MinWidth(100), style.Height(26), style.Padding(0, 7), style.Gap(5), style.Align(style.Center), style.Radius(6), style.Background(cardBgFn), style.BorderWidth(1), style.BorderColor(orangeBorderFn)).
					Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(12), style.TextColor(subtleFn), style.NoShrink(true))
						}
						ui.TextInputBase(doc.findQuery).
							Placeholder("在当前文件中查找…").
							OnSubmit(func() {
								pal := theme.For(p.store.DarkSig().Peek())
								p.stepFindMatch(pal, doc, p.liveDocContent(doc, filePath), isReadingMemo.Peek(), 1)
							}).
							Key("find-in-"+doc.path).
							Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(inkFn), style.PlaceholderColor(subtleFn)).
							Label("文件内查找")
					})

				// Match count badge (reactive)
				countTextFn := func() string {
					_ = doc.findRev.Get()
					q := doc.findQuery.Get()
					if q == "" {
						return "0/0"
					}
					if len(doc.findMatches) == 0 {
						return "无匹配"
					}
					return fmt.Sprintf("%d/%d", doc.findMatchIdx+1, len(doc.findMatches))
				}
				countColFn := func() style.Color {
					pal := theme.For(p.store.DarkSig().Get())
					_ = doc.findRev.Get()
					if doc.findQuery.Get() == "" {
						return pal.Subtle
					}
					if len(doc.findMatches) == 0 {
						return pal.Red
					}
					return pal.Ink
				}
				ui.Text(countTextFn).
					Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(countColFn), style.NoWrap(true), style.NoShrink(true))

				// Case toggle + prev/next + jump-to-source + close
				ui.Dynamic(func() {
					pal := theme.For(p.store.DarkSig().Get())
					caseSens := doc.findCaseSensitive.Get()
					reading := isReadingMemo.Get()
					_ = doc.findRev.Get()

					caseBtn := compactKeycap(pal, "", "Aa", "区分大小写", caseSens)
					caseBtn.OnClick(func() {
						next := !doc.findCaseSensitive.Peek()
						doc.findCaseSensitive.Set(next)
						doc.findLastCase = !next // force refresh
					})

					prevBtn := iconKeycapSized(pal, "chevron-up", "上一处", "上一处匹配", false, 24)
					prevBtn.OnClick(func() {
						p.stepFindMatch(pal, doc, p.liveDocContent(doc, filePath), reading, -1)
					})
					nextBtn := iconKeycapSized(pal, "chevron-down", "下一处", "下一处匹配", false, 24)
					nextBtn.OnClick(func() {
						p.stepFindMatch(pal, doc, p.liveDocContent(doc, filePath), reading, 1)
					})

					if reading && isMD && len(doc.findMatches) > 0 {
						jumpBtn := compactKeycap(pal, "code", "定位源码", "在源码中定位当前匹配行", false)
						jumpBtn.OnClick(func() {
							doc.mdMode.Set("source")
							p.applyActiveFindHighlight(pal, doc, p.liveDocContent(doc, filePath), false)
						})
					}

					closeBtn := iconKeycapSized(pal, "x", "关闭查找", "关闭查找栏 (Esc)", false, 24)
					closeBtn.OnClick(func() {
						doc.findOpen.Set(false)
						doc.findReplaceOpen.Set(false)
					})
				})
			})

			// Optional Replace row in editable Code/Source mode (persistent TextInputBase while open)
			ui.Show(func() bool {
				return doc.findReplaceOpen.Get() && !isReadingMemo.Get()
			}, func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Width(24), style.NoShrink(true))
					ui.Row().
						Style(style.Grow(1), style.MinWidth(100), style.Height(26), style.Padding(0, 7), style.Gap(5), style.Align(style.Center), style.Radius(6), style.Background(cardBgFn), style.BorderWidth(1), style.BorderColor(borderFn)).
						Children(func() {
							ui.TextInputBase(doc.findReplaceText).
								Placeholder("替换为…").
								OnSubmit(func() {
									p.replaceCurrentFindMatch(theme.For(p.store.DarkSig().Peek()), doc)
								}).
								Key("replace-in-"+doc.path).
								Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(inkFn), style.PlaceholderColor(subtleFn)).
								Label("替换文本")
						})
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						repOne := compactKeycap(pal, "", "替换", "替换当前匹配项", false)
						repOne.OnClick(func() {
							p.replaceCurrentFindMatch(pal, doc)
						})
						repAll := compactKeycap(pal, "", "全部替换", "替换文件中所有匹配项", false)
						repAll.OnClick(func() {
							if n := p.replaceAllFindMatches(pal, doc); n > 0 {
								p.store.PushToast(fmt.Sprintf("已替换 %d 处匹配", n), state.ToastSuccess, 2*time.Second)
							}
						})
					})
				})
			})
		})
}

func (p *Panel) renderGoToLineBar(doc *openFileDoc) {
	doc.ensureSignals()

	wellBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).WellBg }
	borderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Border }
	cardBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }
	inkFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Ink }
	mutedFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Muted }
	orangeBorderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Orange.Alpha(0.55) }

	jump := func() {
		if doc.binary || doc.editorState == nil || doc.editorState.Buffer == nil {
			return
		}
		pal := theme.For(p.store.DarkSig().Peek())
		lineCount := doc.editorState.Buffer.LineCount()
		ln, err := strconv.Atoi(strings.TrimSpace(doc.gotoLineInput.Peek()))
		if err != nil || ln <= 0 {
			p.store.PushToast("请输入有效的行号", state.ToastWarning, 2*time.Second)
			return
		}
		if lineCount > 0 && ln > lineCount {
			ln = lineCount
		}
		doc.editorState.GoTo(editor.Pos{Line: ln - 1, Col: 0})
		doc.editorState.ScrollTo(ln - 1)
		doc.editorState.LineBackgrounds = []editor.LineBackground{{
			First: ln - 1,
			Last:  ln - 1,
			Color: pal.OrangeSoft,
		}}
		doc.editorState.Refresh()
		doc.gotoLineOpen.Set(false)
		doc.gotoLineInput.Set("")
	}

	linePromptFn := func() string {
		lc := 1
		if doc.editorState != nil && doc.editorState.Buffer != nil {
			_ = doc.editorState.Version()
			lc = max(1, doc.editorState.Buffer.LineCount())
		}
		return fmt.Sprintf("跳转到行 (1–%d):", lc)
	}

	ui.Row().
		Key("sidecar-goto-line-bar-"+doc.path).
		Style(style.Width(style.Fill), style.Padding(5, 10), style.Gap(6), style.Align(style.Center), style.Background(wellBgFn), style.BorderColor(borderFn), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Text(linePromptFn).
				Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(mutedFn), style.NoWrap(true))
			ui.Row().
				Style(style.Width(110), style.Height(24), style.Padding(0, 7), style.Align(style.Center), style.Radius(6), style.Background(cardBgFn), style.BorderWidth(1), style.BorderColor(orangeBorderFn)).
				Children(func() {
					ui.TextInputBase(doc.gotoLineInput).
						Placeholder("行号").
						OnSubmit(func() {
							jump()
						}).
						Key("goto-in-"+doc.path).
						Style(style.Grow(1), style.Font("monospace"), style.FontSize(12), style.TextColor(inkFn)).
						Label("跳转行号")
				})
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				goBtn := compactKeycap(pal, "", "跳转", "跳转到指定行", true)
				goBtn.OnClick(func() {
					jump()
				})
				closeBtn := iconKeycapSized(pal, "x", "关闭跳转", "关闭跳转行栏", false, 22)
				closeBtn.OnClick(func() {
					doc.gotoLineOpen.Set(false)
					doc.gotoLineInput.Set("")
				})
			})
		})
}

// --- Language Switcher Dropdown (MonacoViewer.tsx 1:1) ---

func (p *Panel) renderLanguageSelectorPill(pal theme.Palette, doc *openFileDoc, langName string) {
	pill := ui.Row().
		Key("sidecar-lang-selector-"+doc.path).
		Style(
			style.Padding(2, 6), style.Gap(3), style.Radius(5),
			style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border),
			style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
			style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true),
		).
		Role(ui.RoleButton).
		Label("语言: " + langName).
		Tooltip("点击切换语法高亮语言")

	pill.Children(func() {
		ui.Text(langName).
			Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(600), style.TextColor(pal.Muted), style.NoWrap(true))
		if svg := theme.Icon("chevron-down"); svg != nil {
			ui.Icon(svg).Style(style.FontSize(9.5), style.TextColor(pal.Subtle))
		}
	})
	pill.PopoverMenuButton(func(m *ui.Menu) {
		m.Item("Plain Text (纯文本)").Checked(langName == "Plain Text").OnClick(func() {
			doc.langOverride = "plaintext"
			if doc.editorState != nil && doc.editorState.Buffer != nil {
				doc.editorState.Buffer.SetLanguage(nil)
				doc.editorState.Refresh()
			}
			p.localRev().Bump()
		})
		m.Separator()
		for _, lang := range editor.Languages() {
			l := lang
			if l == nil || strings.TrimSpace(l.Name) == "" {
				continue
			}
			m.Item(l.Name).Checked(strings.EqualFold(langName, l.Name)).OnClick(func() {
				doc.langOverride = l.Name
				if doc.editorState != nil && doc.editorState.Buffer != nil {
					doc.editorState.Buffer.SetLanguage(l)
					doc.editorState.Refresh()
				}
				p.localRev().Bump()
			})
		}
	}, sidecarPopoverMenuButtonOptions(pal))
}

// --- Markdown Split Live View (Editor + Real-time Preview side-by-side) ---

func (p *Panel) renderMarkdownSplitView(doc *openFileDoc, filePath string, c *ui.Context) {
	borderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Border }

	ui.Row().
		Key("sidecar-md-split-row-"+doc.path).
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			// Left half: live editable source (stays mounted across edits & theme toggles)
			ui.Column().
				Key("sidecar-md-split-editor").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(160), style.BorderColor(borderFn), style.BorderWidth(0, 1, 0, 0)).
				Children(func() {
					if doc.editorState != nil {
						editor.View(doc.editorState).Style(style.Grow(1), style.Width(style.Fill))
					}
				})

			// Right half: real-time rendered Markdown preview subscribing reactively to editor buffer version
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				_ = p.store.ActiveSessionSig().Get()
				snap := p.snapshot()
				mdOpts := p.newMarkdownOptions(pal, snap, filePath, c)
				liveSrcFn := func() string {
					p.localRev().Track()
					if doc.editorState != nil && doc.editorState.Buffer != nil {
						_ = doc.editorState.Version()
						return bufferContent(doc.editorState.Buffer)
					}
					return p.liveDocContent(doc, filePath)
				}
				ui.ScrollView().
					Key("sidecar-md-split-preview-"+doc.path).
					TrackScroll(doc.previewScroll).
					Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(160), style.Background(pal.CardBg)).
					Children(func() {
						ui.Column().
							Style(style.Width(style.Fill), style.Padding(18, 20, 32, 20)).
							Children(func() {
								mv := markdown.View(liveSrcFn, mdOpts)
								mv.Style(style.Width(style.Fill))
								doc.mdView = mv
							})
					})
			})
		})
}

func scrollMarkdownToHeading(doc *openFileDoc, src string, headingIdx, line int) {
	if doc == nil {
		return
	}
	// Prefer MyGo 1.0 native markdown ViewElement.ScrollToAnchor when headings are available.
	if doc.mdView != nil {
		if mdHeadings := doc.mdView.Headings(); headingIdx >= 0 && headingIdx < len(mdHeadings) {
			if anchor := mdHeadings[headingIdx].Anchor; anchor != "" && doc.mdView.ScrollToAnchor(anchor) {
				return
			}
		}
	}
	if line <= 0 || doc.previewScroll == nil {
		return
	}
	totalLines := strings.Count(src, "\n") + 1
	maxY := doc.previewScroll.MaxY()
	if totalLines <= 1 || maxY <= 0 {
		return
	}
	ratio := float32(line-1) / float32(totalLines-1)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	doc.previewScroll.ScrollTo(0, ratio*maxY)
}

// --- Rich Diagram Preview helpers (.mmd / .mermaid / .svg) ---

func isMermaidFile(filePath string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filePath)))
	return ext == ".mmd" || ext == ".mermaid"
}

func isSVGFile(filePath string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filePath)))
	return ext == ".svg"
}

func (p *Panel) openRichDiagramPreview(snap panelSnapshot, filePath, liveContent string) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	name := pathBase(filePath)
	if name == "" {
		name = filePath
	}

	if isMermaidFile(filePath) {
		if p.canFetch() && fullPath != "" {
			q := url.Values{}
			q.Set("path", fullPath)
			q.Set("kind", "mermaid")
			q.Set("embed", "1")
			if snap.sessionID != "" {
				q.Set("session_id", snap.sessionID)
			}
			if snap.connectionID != "" {
				q.Set("connection_id", snap.connectionID)
			}
			p.OpenPreview(plugins_host.ViewerSpec{
				Kind:      plugins_host.KindHTML,
				Title:     name,
				Subtitle:  "Mermaid 图表预览 · " + fullPath,
				TargetURL: "/sidecar-preview?" + q.Encode(),
				LocalPath: fullPath,
				IconName:  "layers",
			})
			p.store.Update(func(st *state.State) {
				st.Sidecar.SelectedFilePath = filePath
			})
			return
		}
		if liveContent == "" {
			if cached, ok := p.cachedFileContent(filePath); ok {
				liveContent = cached
			}
		}
		p.OpenInlinePreview("mermaid", name, liveContent)
		return
	}

	if isSVGFile(filePath) {
		if p.canFetch() && fullPath != "" {
			q := url.Values{}
			q.Set("path", fullPath)
			if snap.sessionID != "" {
				q.Set("session_id", snap.sessionID)
			}
			if snap.connectionID != "" {
				q.Set("connection_id", snap.connectionID)
			}
			p.OpenPreview(plugins_host.ViewerSpec{
				Kind:      plugins_host.KindHTML,
				Title:     name,
				Subtitle:  "SVG 矢量图预览 · " + fullPath,
				TargetURL: "/api/v1/files/raw?" + q.Encode(),
				LocalPath: fullPath,
				IconName:  "image",
			})
			p.store.Update(func(st *state.State) {
				st.Sidecar.SelectedFilePath = filePath
			})
			return
		}
		if liveContent == "" {
			if cached, ok := p.cachedFileContent(filePath); ok {
				liveContent = cached
			}
		}
		p.OpenInlinePreview("svg", name, liveContent)
		return
	}
}

// --- Editor Font Size, Line Numbers & Context Menu ---

func (p *Panel) effectiveCodeFontSize() float32 {
	if p == nil || p.codeFontSize < 10 {
		return 12.5
	}
	if p.codeFontSize > 22 {
		return 22
	}
	return p.codeFontSize
}

func (p *Panel) adjustCodeFontSize(delta float32) {
	cur := p.effectiveCodeFontSize()
	next := cur + delta
	if next < 10 {
		next = 10
	}
	if next > 22 {
		next = 22
	}
	p.codeFontSize = next
	p.localRev().Bump()
}

func (p *Panel) attachEditorContextMenu(
	snap panelSnapshot,
	doc *openFileDoc,
	filePath, fullPath, langName string,
	c *ui.Context,
) {
	if doc == nil || doc.editorState == nil {
		return
	}
	doc.editorState.ContextMenu = func(m *ui.Menu) {
		m.Separator()
		m.Item("引用到对话").OnClick(func() {
			sel := doc.editorState.SelectedText()
			startLine, endLine := 0, 0
			if sel != "" && doc.editorState.Buffer != nil {
				s := doc.editorState.Selection()
				lo, hi := s.Anchor, s.Head
				if lo > hi {
					lo, hi = hi, lo
				}
				startLine = doc.editorState.Buffer.Pos(lo).Line + 1
				endLine = doc.editorState.Buffer.Pos(hi).Line + 1
			}
			p.quoteSelectionOrFileToComposer(snap, filePath, sel, langName, startLine, endLine)
		})
		m.Item("查找 / 替换").Trailing("Ctrl+F").OnClick(func() {
			doc.findOpen.Set(true)
		})
		m.Item("跳转到行…").Trailing("Ctrl+G").OnClick(func() {
			doc.gotoLineOpen.Set(true)
		})
		m.Separator()
		m.Item("在文件树中定位").OnClick(func() {
			p.revealFileInTree(snap, filePath)
		})
		m.Item("复制完整路径").OnClick(func() {
			writeClipboard(c, fullPath)
			p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
		})
	}
}

// renderFileMoreMenu renders the "更多操作" overflow menu on the File Viewer toolbar.
func (p *Panel) renderFileMoreMenu(
	pal theme.Palette,
	snap panelSnapshot,
	doc *openFileDoc,
	filePath, fullPath string,
	isReadingMode bool,
	isHeavy bool,
	heavySpec plugins_host.ViewerSpec,
	c *ui.Context,
) {
	moreBtn := iconKeycapSized(pal, "more-horizontal", "更多文件操作", "更多文件与编辑器操作", false, 24)
	moreBtn.PopoverMenuButton(func(m *ui.Menu) {
		if !doc.binary {
			m.Item("复制全文").OnClick(func() {
				writeClipboard(c, p.liveDocContent(doc, filePath))
				p.store.PushToast("已复制文件内容到剪贴板", state.ToastSuccess, 2*time.Second)
			})
		}
		m.Item("复制相对路径").OnClick(func() {
			rel := displayRelPath(snap.workspace, fullPath)
			if rel == "" {
				rel = fullPath
			}
			writeClipboard(c, rel)
			p.store.PushToast("已复制相对路径", state.ToastSuccess, 2*time.Second)
		})
		m.Item("作为附件添加到对话").OnClick(func() {
			p.attachFileToComposer(snap, filePath)
		})
		m.Item("下载 / 另存为").OnClick(func() {
			p.downloadWorkspaceFile(snap, filePath)
		})
		if snap.connectionID == "" || snap.connectionID == "local" {
			m.Item("在文件管理器中显示").OnClick(func() {
				p.revealInExplorer(snap, fullPath)
			})
		}
		m.Item("复制文件 (剪贴板)").OnClick(func() {
			p.stageCopyFilesToClipboard(snap, []string{fullPath}, c)
		})

		if !doc.binary && !isReadingMode {
			m.Separator()
			showLN := p.codeLineNumbers != editor.LineNumbersOff
			m.Item("显示行号").Checked(showLN).OnClick(func() {
				if showLN {
					p.codeLineNumbers = editor.LineNumbersOff
				} else {
					p.codeLineNumbers = editor.LineNumbersOn
				}
				p.localRev().Bump()
			})
			m.Item("自动换行").Checked(p.codeWrap).OnClick(func() {
				p.codeWrap = !p.codeWrap
				p.localRev().Bump()
			})
			m.Item("查找 / 替换").Trailing("Ctrl+F").OnClick(func() {
				doc.findOpen.Set(true)
			})
			m.Item("跳转到行…").Trailing("Ctrl+G").OnClick(func() {
				doc.gotoLineOpen.Set(true)
			})
			m.Separator()
			m.Item(fmt.Sprintf("放大字号 (当前 %.1fpx)", p.effectiveCodeFontSize())).OnClick(func() {
				p.adjustCodeFontSize(1.0)
			})
			m.Item("缩小字号").OnClick(func() {
				p.adjustCodeFontSize(-1.0)
			})
			m.Item("重置默认字号").OnClick(func() {
				p.codeFontSize = 12.5
				p.localRev().Bump()
			})
		}

		if isHeavy {
			m.Separator()
			m.Item("在浏览器中独立预览").OnClick(func() {
				p.effectivePluginHost().OpenSpecExternal(heavySpec, c)
			})
		} else if isMermaidFile(filePath) || isSVGFile(filePath) {
			m.Separator()
			m.Item("打开图形预览").OnClick(func() {
				p.openRichDiagramPreview(snap, filePath, p.liveDocContent(doc, filePath))
			})
		}
	}, sidecarPopoverMenuButtonOptions(pal))
}
