package sidecar

import (
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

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
	if query == "" || content == "" {
		return nil
	}
	hay := content
	needle := query
	if !caseSensitive {
		hay = strings.ToLower(content)
		needle = strings.ToLower(query)
	}
	if len(needle) == 0 {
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
	searchFrom := 0
	for len(out) < 2000 && searchFrom <= len(hay)-len(needle) {
		idx := strings.Index(hay[searchFrom:], needle)
		if idx < 0 {
			break
		}
		start := searchFrom + idx
		end := start + len(needle)
		// Guard against rare UTF-8 case folding length differences.
		if end > len(content) {
			end = len(content)
		}
		line, col := findLineCol(start)
		out = append(out, textMatchRange{
			Start: start,
			End:   end,
			Line:  line,
			Col:   col,
		})
		step := len(needle)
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
	var bufVer uint64
	if doc.editorState != nil && doc.editorState.Buffer != nil {
		bufVer = doc.editorState.Buffer.Version()
	}
	if !doc.findOpen || doc.findQuery == "" {
		if len(doc.findMatches) > 0 || doc.findLastQuery != "" {
			doc.findMatches = nil
			doc.findLastQuery = ""
			doc.findMatchIdx = 0
			if doc.editorState != nil {
				doc.editorState.Find("")
				doc.editorState.LineBackgrounds = nil
			}
		}
		return
	}
	if doc.findLastQuery == doc.findQuery && doc.findLastCase == doc.findCaseSensitive && doc.findLastVersion == bufVer {
		return
	}
	doc.findLastQuery = doc.findQuery
	doc.findLastCase = doc.findCaseSensitive
	doc.findLastVersion = bufVer
	doc.findMatches = computeTextMatches(content, doc.findQuery, doc.findCaseSensitive)
	if len(doc.findMatches) == 0 {
		doc.findMatchIdx = 0
		if doc.editorState != nil {
			doc.editorState.Find("")
			doc.editorState.LineBackgrounds = nil
		}
		return
	}
	if doc.findMatchIdx >= len(doc.findMatches) {
		doc.findMatchIdx = 0
	}
	p.applyActiveFindHighlight(pal, doc, content, isReadingMode)
}

func (p *Panel) applyActiveFindHighlight(pal theme.Palette, doc *openFileDoc, content string, isReadingMode bool) {
	if doc == nil || len(doc.findMatches) == 0 {
		return
	}
	if doc.findMatchIdx < 0 {
		doc.findMatchIdx = len(doc.findMatches) - 1
	}
	if doc.findMatchIdx >= len(doc.findMatches) {
		doc.findMatchIdx = 0
	}
	cur := doc.findMatches[doc.findMatchIdx]

	if !isReadingMode && doc.editorState != nil && doc.editorState.Buffer != nil {
		doc.editorState.Find(doc.findQuery)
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
	} else if isReadingMode {
		totalLines := strings.Count(content, "\n") + 1
		if totalLines > 1 && doc.previewScroll.MaxY > 0 {
			ratio := float32(cur.Line-1) / float32(totalLines-1)
			doc.previewScroll.Y = ratio * doc.previewScroll.MaxY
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
}

func (p *Panel) replaceCurrentFindMatch(pal theme.Palette, doc *openFileDoc) {
	if doc == nil || doc.binary || doc.editorState == nil || doc.editorState.Buffer == nil || len(doc.findMatches) == 0 {
		return
	}
	if doc.findMatchIdx < 0 || doc.findMatchIdx >= len(doc.findMatches) {
		doc.findMatchIdx = 0
	}
	m := doc.findMatches[doc.findMatchIdx]
	doc.editorState.Buffer.Edit(editor.Edit{Start: m.Start, End: m.End, Text: doc.findReplaceText})
	doc.findLastVersion = 0
	p.syncDocFindMatches(pal, doc, bufferContent(doc.editorState.Buffer), false)
}

func (p *Panel) replaceAllFindMatches(pal theme.Palette, doc *openFileDoc) int {
	if doc == nil || doc.binary || doc.editorState == nil || doc.editorState.Buffer == nil || len(doc.findMatches) == 0 {
		return 0
	}
	matches := append([]textMatchRange(nil), doc.findMatches...)
	edits := make([]editor.Edit, len(matches))
	for i, m := range matches {
		edits[i] = editor.Edit{Start: m.Start, End: m.End, Text: doc.findReplaceText}
	}
	doc.editorState.Buffer.Edit(edits...)
	doc.findLastVersion = 0
	p.syncDocFindMatches(pal, doc, bufferContent(doc.editorState.Buffer), false)
	return len(matches)
}

func (p *Panel) renderFileFindBar(
	c *ui.Context,
	pal theme.Palette,
	doc *openFileDoc,
	content string,
	isReadingMode bool,
	isMD bool,
) {
	if !doc.findOpen {
		return
	}

	p.syncDocFindMatches(pal, doc, content, isReadingMode)

	ui.Column(c).
		Key("sidecar-file-find-bar-"+doc.path).
		FillWidth().
		Padding(6, 10).
		Gap(5).
		Background(pal.WellBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Find row
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				if !isReadingMode {
					repToggle := iconKeycapSized(c, pal, "chevron-right", "展开替换", "切换查找并替换", doc.findReplaceOpen, 24)
					if doc.findReplaceOpen {
						repToggle = iconKeycapSized(c, pal, "chevron-down", "收起替换", "收起替换栏", true, 24)
					}
					if repToggle.Clicked() {
						doc.findReplaceOpen = !doc.findReplaceOpen
					}
				}

				ui.Row(c).
					Grow(1).
					MinWidth(100).
					Height(26).
					Padding(0, 7).
					Gap(5).
					AlignItems(ui.Center).
					Radius(6).
					Background(pal.CardBg).
					Border(1, pal.Orange.Alpha(0.5)).
					Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(c, svg).FontSize(12).TextColor(pal.Subtle).Shrink(0)
						}
						in := ui.TextInputBase(c.Key("find-in-"+doc.path), &doc.findQuery).
							Grow(1).
							MinWidth(0).
							FontSize(12).
							TextColor(pal.Ink).
							Placeholder("在当前文件中查找…").
							PlaceholderColor(pal.Subtle).
							Label("文件内查找")
						if in.Submitted() {
							p.stepFindMatch(pal, doc, content, isReadingMode, 1)
						}
					})

				// Match count badge
				countText := "0/0"
				countCol := pal.Subtle
				if doc.findQuery != "" {
					if len(doc.findMatches) == 0 {
						countText = "无匹配"
						countCol = pal.Red
					} else {
						countText = fmt.Sprintf("%d/%d", doc.findMatchIdx+1, len(doc.findMatches))
						countCol = pal.Ink
					}
				}
				ui.Text(c, countText).
					Font("monospace").
					FontSize(11).
					FontWeight(600).
					TextColor(countCol).
					NoWrap().
					Shrink(0)

				// Case-sensitive toggle
				caseBtn := compactKeycap(c, pal, "", "Aa", "区分大小写", doc.findCaseSensitive)
				if caseBtn.Clicked() {
					doc.findCaseSensitive = !doc.findCaseSensitive
					doc.findLastCase = !doc.findCaseSensitive // force refresh
				}

				prevBtn := iconKeycapSized(c, pal, "chevron-up", "上一处", "上一处匹配", false, 24)
				if prevBtn.Clicked() {
					p.stepFindMatch(pal, doc, content, isReadingMode, -1)
				}
				nextBtn := iconKeycapSized(c, pal, "chevron-down", "下一处", "下一处匹配", false, 24)
				if nextBtn.Clicked() {
					p.stepFindMatch(pal, doc, content, isReadingMode, 1)
				}

				if isReadingMode && isMD && len(doc.findMatches) > 0 {
					jumpBtn := compactKeycap(c, pal, "code", "定位源码", "在源码中定位当前匹配行", false)
					if jumpBtn.Clicked() {
						doc.mdMode = "source"
						p.applyActiveFindHighlight(pal, doc, content, false)
					}
				}

				closeBtn := iconKeycapSized(c, pal, "x", "关闭查找", "关闭查找栏 (Esc)", false, 24)
				if closeBtn.Clicked() {
					doc.findOpen = false
					doc.findReplaceOpen = false
					p.syncDocFindMatches(pal, doc, content, isReadingMode)
				}
			})

			// Optional Replace row in editable Code/Source mode
			if doc.findReplaceOpen && !isReadingMode {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Width(24).Shrink(0)
					ui.Row(c).
						Grow(1).
						MinWidth(100).
						Height(26).
						Padding(0, 7).
						Gap(5).
						AlignItems(ui.Center).
						Radius(6).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Children(func() {
							in := ui.TextInputBase(c.Key("replace-in-"+doc.path), &doc.findReplaceText).
								Grow(1).
								MinWidth(0).
								FontSize(12).
								TextColor(pal.Ink).
								Placeholder("替换为…").
								PlaceholderColor(pal.Subtle).
								Label("替换文本")
							if in.Submitted() {
								p.replaceCurrentFindMatch(pal, doc)
							}
						})
					repOne := compactKeycap(c, pal, "", "替换", "替换当前匹配项", false)
					if repOne.Clicked() {
						p.replaceCurrentFindMatch(pal, doc)
					}
					repAll := compactKeycap(c, pal, "", "全部替换", "替换文件中所有匹配项", false)
					if repAll.Clicked() {
						if n := p.replaceAllFindMatches(pal, doc); n > 0 {
							p.store.PushToast(fmt.Sprintf("已替换 %d 处匹配", n), state.ToastSuccess, 2*time.Second)
						}
					}
				})
			}
		})
}

func (p *Panel) renderGoToLineBar(c *ui.Context, pal theme.Palette, doc *openFileDoc, lineCount int) {
	if !doc.gotoLineOpen || doc.binary || doc.editorState == nil {
		return
	}
	jump := func() {
		ln, err := strconv.Atoi(strings.TrimSpace(doc.gotoLineInput))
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
		doc.gotoLineOpen = false
		doc.gotoLineInput = ""
	}

	ui.Row(c).
		Key("sidecar-goto-line-bar-"+doc.path).
		FillWidth().
		Padding(5, 10).
		Gap(6).
		AlignItems(ui.Center).
		Background(pal.WellBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			ui.Text(c, fmt.Sprintf("跳转到行 (1–%d):", max(1, lineCount))).
				FontSize(11.5).
				FontWeight(600).
				TextColor(pal.Muted).
				NoWrap()
			ui.Row(c).
				Width(110).
				Height(24).
				Padding(0, 7).
				AlignItems(ui.Center).
				Radius(6).
				Background(pal.CardBg).
				Border(1, pal.Orange.Alpha(0.55)).
				Children(func() {
					in := ui.TextInputBase(c.Key("goto-in-"+doc.path), &doc.gotoLineInput).
						Grow(1).
						Font("monospace").
						FontSize(12).
						TextColor(pal.Ink).
						Placeholder("行号").
						Label("跳转行号")
					if in.Submitted() {
						jump()
					}
				})
			goBtn := compactKeycap(c, pal, "", "跳转", "跳转到指定行", true)
			if goBtn.Clicked() {
				jump()
			}
			closeBtn := iconKeycapSized(c, pal, "x", "关闭跳转", "关闭跳转行栏", false, 22)
			if closeBtn.Clicked() {
				doc.gotoLineOpen = false
				doc.gotoLineInput = ""
			}
		})
}

// --- Language Switcher Dropdown (MonacoViewer.tsx 1:1) ---

func (p *Panel) renderLanguageSelectorPill(c *ui.Context, pal theme.Palette, doc *openFileDoc, langName string) {
	pill := ui.Row(c).
		Key("sidecar-lang-selector-"+doc.path).
		Padding(2, 6).
		Gap(3).
		Radius(5).
		Background(pal.WellBg).
		Border(1, pal.Border).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label("语言: " + langName).
		Tooltip("点击切换语法高亮语言").
		Shrink(0)
	if pill.Hovered() {
		pill.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	pill.Children(func() {
		ui.Text(c, langName).
			Font("monospace").
			FontSize(10).
			FontWeight(600).
			TextColor(pal.Muted).
			NoWrap()
		if svg := theme.Icon("chevron-down"); svg != nil {
			ui.Icon(c, svg).FontSize(9.5).TextColor(pal.Subtle)
		}
	})
	pill.PopoverMenuButton(func(m *ui.Menu) {
		if m.Item("Plain Text (纯文本)").Checked(langName == "Plain Text").Chosen() {
			doc.langOverride = "plaintext"
			if doc.editorState != nil && doc.editorState.Buffer != nil {
				doc.editorState.Buffer.SetLanguage(nil)
			}
		}
		m.Separator()
		for _, lang := range editor.Languages() {
			l := lang
			if l == nil || strings.TrimSpace(l.Name) == "" {
				continue
			}
			if m.Item(l.Name).Checked(strings.EqualFold(langName, l.Name)).Chosen() {
				doc.langOverride = l.Name
				if doc.editorState != nil && doc.editorState.Buffer != nil {
					doc.editorState.Buffer.SetLanguage(l)
				}
			}
		}
	}, sidecarPopoverMenuButtonOptions(pal))
}

// --- Markdown Split Live View (Editor + Real-time Preview side-by-side) ---

func (p *Panel) renderMarkdownSplitView(c *ui.Context, pal theme.Palette, doc *openFileDoc, curContent string) {
	ui.Row(c).
		Key("sidecar-md-split-row-"+doc.path).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			// Left half: live editable source
			ui.Column(c).
				Key("sidecar-md-split-editor").
				Grow(1).
				FillHeight().
				MinWidth(160).
				BorderWidth(0, 1, 0, 0).
				BorderColor(pal.Border).
				Children(func() {
					doc.editorState.ReadOnly = false
					doc.editorState.SoftWrap = p.codeWrap
					doc.editorState.LineNumbers = p.codeLineNumbers
					doc.editorState.Font = ui.Font{Family: "monospace", Size: p.effectiveCodeFontSize()}
					doc.editorState.Theme = p.editorTheme(c, pal)
					editor.View(c, doc.editorState).Grow(1).FillWidth()
				})

			// Right half: real-time rendered Markdown preview
			p.mdOpts.Theme = theme.MarkdownTheme(pal)
			p.mdOpts.WrapCode = true
			ui.Scroll(c).
				Key("sidecar-md-split-preview-"+doc.path).
				TrackScroll(&doc.previewScroll).
				Grow(1).
				FillHeight().
				MinWidth(160).
				Background(pal.CardBg).
				Children(func() {
					ui.Column(c).
						FillWidth().
						Padding(18, 20, 32, 20).
						Children(func() {
							markdown.View(c, curContent, &p.mdOpts)
						})
				})
		})
}

func scrollMarkdownToHeading(doc *openFileDoc, src string, line int) {
	if doc == nil || line <= 0 {
		return
	}
	totalLines := strings.Count(src, "\n") + 1
	if totalLines <= 1 || doc.previewScroll.MaxY <= 0 {
		return
	}
	ratio := float32(line-1) / float32(totalLines-1)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	doc.previewScroll.Y = ratio * doc.previewScroll.MaxY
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

func (p *Panel) openRichDiagramPreview(snap panelSnapshot, filePath, liveContent string, svc ui.Services) {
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
	_ = svc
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
}

func (p *Panel) attachEditorContextMenu(
	snap panelSnapshot,
	doc *openFileDoc,
	filePath, fullPath, langName string,
	svc ui.Services,
) {
	if doc == nil || doc.editorState == nil {
		return
	}
	doc.editorState.ContextMenu = func(m *ui.Menu) {
		m.Separator()
		if m.Item("引用到对话").Chosen() {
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
		}
		if m.Item("查找 / 替换").Trailing("Ctrl+F").Chosen() {
			doc.findOpen = true
		}
		if m.Item("跳转到行…").Trailing("Ctrl+G").Chosen() {
			doc.gotoLineOpen = true
		}
		m.Separator()
		if m.Item("在文件树中定位").Chosen() {
			p.revealFileInTree(snap, filePath)
		}
		if m.Item("复制完整路径").Chosen() {
			svc.WriteClipboard(fullPath)
			p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
		}
	}
}

// renderFileMoreMenu renders the "更多操作" overflow menu on the File Viewer toolbar.
func (p *Panel) renderFileMoreMenu(
	c *ui.Context,
	pal theme.Palette,
	snap panelSnapshot,
	doc *openFileDoc,
	filePath, fullPath, curContent string,
	isReadingMode bool,
	isHeavy bool,
	heavySpec plugins_host.ViewerSpec,
	svc ui.Services,
) {
	moreBtn := iconKeycapSized(c, pal, "more-horizontal", "更多文件操作", "更多文件与编辑器操作", false, 24)
	moreBtn.PopoverMenuButton(func(m *ui.Menu) {
		if !doc.binary {
			if m.Item("复制全文").Chosen() {
				svc.WriteClipboard(curContent)
				p.store.PushToast("已复制文件内容到剪贴板", state.ToastSuccess, 2*time.Second)
			}
		}
		if m.Item("复制相对路径").Chosen() {
			rel := displayRelPath(snap.workspace, fullPath)
			if rel == "" {
				rel = fullPath
			}
			svc.WriteClipboard(rel)
			p.store.PushToast("已复制相对路径", state.ToastSuccess, 2*time.Second)
		}
		if m.Item("作为附件添加到对话").Chosen() {
			p.attachFileToComposer(snap, filePath, svc)
		}
		if m.Item("下载 / 另存为").Chosen() {
			p.downloadWorkspaceFile(snap, filePath, svc)
		}
		if snap.connectionID == "" || snap.connectionID == "local" {
			if m.Item("在文件管理器中显示").Chosen() {
				p.revealInExplorer(snap, fullPath)
			}
		}
		if m.Item("复制文件 (剪贴板)").Chosen() {
			p.stageCopyFilesToClipboard(snap, []string{fullPath}, svc)
		}

		if !doc.binary && !isReadingMode {
			m.Separator()
			showLN := p.codeLineNumbers != editor.LineNumbersOff
			if m.Item("显示行号").Checked(showLN).Chosen() {
				if showLN {
					p.codeLineNumbers = editor.LineNumbersOff
				} else {
					p.codeLineNumbers = editor.LineNumbersOn
				}
			}
			if m.Item("自动换行").Checked(p.codeWrap).Chosen() {
				p.codeWrap = !p.codeWrap
			}
			if m.Item("查找 / 替换").Trailing("Ctrl+F").Chosen() {
				doc.findOpen = true
			}
			if m.Item("跳转到行…").Trailing("Ctrl+G").Chosen() {
				doc.gotoLineOpen = true
			}
			m.Separator()
			if m.Item(fmt.Sprintf("放大字号 (当前 %.1fpx)", p.effectiveCodeFontSize())).Chosen() {
				p.adjustCodeFontSize(1.0)
			}
			if m.Item("缩小字号").Chosen() {
				p.adjustCodeFontSize(-1.0)
			}
			if m.Item("重置默认字号").Chosen() {
				p.codeFontSize = 12.5
			}
		}

		if isHeavy {
			m.Separator()
			if m.Item("在浏览器中独立预览").Chosen() {
				p.effectivePluginHost().OpenSpecExternal(heavySpec, svc)
			}
		} else if isMermaidFile(filePath) || isSVGFile(filePath) {
			m.Separator()
			if m.Item("打开图形预览").Chosen() {
				p.openRichDiagramPreview(snap, filePath, curContent, svc)
			}
		}
	}, sidecarPopoverMenuButtonOptions(pal))
}
