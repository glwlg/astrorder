package sidecar

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type sidecarSheetEntry struct {
	data   *api.SheetPreviewResponse
	errMsg string
}

type sheetViewState struct {
	activeSheetIdx int
	searchText     string
	sortCol        int // -1 = none
	sortAsc        bool
	selectedCol    int // -1 = none
	listState      ui.ListState

	// Memoized filtered/sorted row projection so scrolling stays zero-alloc & 60fps.
	cacheDataPtr   *api.SheetPreviewResponse
	cacheSheetIdx  int
	cacheQuery     string
	cacheSortCol   int
	cacheSortAsc   bool
	cachedRows     []sheetIndexedRow
	cachedColW     []float32
	cachedTotalW   float32
	cachedStatsCol int
	cachedStatsTxt string
}

type sheetIndexedRow struct {
	rowNum int
	cells  []string
	raw    []any
}

func isNativeSheetFile(filePath string) bool {
	clean := strings.TrimSpace(filePath)
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(clean, `\`, "/")))
	switch ext {
	case ".xlsx", ".csv", ".tsv":
		return true
	default:
		return false
	}
}

func (p *Panel) sheetStateFor(filePath string) *sheetViewState {
	if p.sheetStates == nil {
		p.sheetStates = make(map[string]*sheetViewState)
	}
	st := p.sheetStates[filePath]
	if st == nil {
		st = &sheetViewState{
			sortCol:        -1,
			selectedCol:    -1,
			cachedStatsCol: -2,
		}
		p.sheetStates[filePath] = st
	}
	return st
}

func (p *Panel) isSheetWebViewForced(filePath string) bool {
	if p == nil || filePath == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sheetForceWebView[filePath]
}

func (p *Panel) setSheetWebViewForced(filePath string, forced bool) {
	if p == nil || filePath == "" {
		return
	}
	p.mu.Lock()
	if p.sheetForceWebView == nil {
		p.sheetForceWebView = make(map[string]bool)
	}
	if forced {
		p.sheetForceWebView[filePath] = true
	} else {
		delete(p.sheetForceWebView, filePath)
	}
	p.mu.Unlock()
}

func (p *Panel) openSheetInWebView(snap panelSnapshot, filePath string) {
	if p == nil || filePath == "" {
		return
	}
	fullPath := resolveFullPath(snap.workspace, filePath)
	p.setOfficeMode(filePath, officeModeWebView)
	spec, ok := plugins_host.ViewerSpecForFile(filePath, fullPath, snap.sessionID, snap.connectionID)
	if !ok {
		q := url.Values{}
		q.Set("path", fullPath)
		q.Set("kind", plugins_host.KindXLSX)
		q.Set("embed", "1")
		if s := strings.TrimSpace(snap.sessionID); s != "" {
			q.Set("session_id", s)
		}
		if cid := strings.TrimSpace(snap.connectionID); cid != "" {
			q.Set("connection_id", cid)
		}
		spec = plugins_host.ViewerSpec{
			Kind:      plugins_host.KindXLSX,
			Title:     pathBase(filePath),
			Subtitle:  plugins_host.KindDisplayLabel(plugins_host.KindXLSX) + " · " + fullPath,
			TargetURL: "/sidecar-preview?" + q.Encode(),
			LocalPath: fullPath,
		}
	}
	p.mu.Lock()
	p.lastAutoPreviewPath = filePath
	p.inlinePreviewKind = ""
	p.inlinePreviewTitle = ""
	p.inlinePreviewCode = ""
	p.mu.Unlock()
	p.setPreviewSpec(spec)
	if p.store != nil {
		p.store.Update(func(st *state.State) {
			st.Sidecar.SelectedFilePath = filePath
		})
	}
	if snap.tab != state.SidecarPreview {
		p.OpenTab(state.SidecarPreview)
	}
}

func (p *Panel) fetchSheetPreview(snap panelSnapshot, filePath string, svc ui.Services) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	p.mu.Lock()
	if p.sheetLoadingMap == nil {
		p.sheetLoadingMap = make(map[string]bool)
	}
	if p.sheetRequested == nil {
		p.sheetRequested = make(map[string]bool)
	}
	p.sheetLoadingMap[filePath] = true
	p.sheetRequested[filePath] = true
	p.mu.Unlock()

	if !p.canFetch() {
		p.mu.Lock()
		delete(p.sheetLoadingMap, filePath)
		if p.sheetCache == nil {
			p.sheetCache = make(map[string]*sidecarSheetEntry)
		}
		p.sheetCache[filePath] = &sidecarSheetEntry{errMsg: "未连接后端服务，无法解析电子表格"}
		p.mu.Unlock()
		svc.Invalidate()
		return
	}

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		resp, err := p.client.PreviewSheet(ctx, fullPath, snap.sessionID, snap.connectionID, 2500, 120)
		entry := &sidecarSheetEntry{}
		if err != nil {
			entry.errMsg = err.Error()
		} else {
			cp := resp
			entry.data = &cp
		}
		p.mu.Lock()
		delete(p.sheetLoadingMap, filePath)
		if p.sheetCache == nil {
			p.sheetCache = make(map[string]*sidecarSheetEntry)
		}
		p.sheetCache[filePath] = entry
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Panel) reloadSheetPreview(snap panelSnapshot, filePath string, svc ui.Services) {
	p.mu.Lock()
	delete(p.sheetCache, filePath)
	delete(p.sheetRequested, filePath)
	p.mu.Unlock()
	if st := p.sheetStates[filePath]; st != nil {
		st.cacheDataPtr = nil
	}
	p.fetchSheetPreview(snap, filePath, svc)
}

func sheetCellText(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return ""
		}
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "TRUE"
		}
		return "FALSE"
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

func parseSheetFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case string:
		s := strings.ReplaceAll(strings.TrimSpace(x), ",", "")
		if s == "" || (len(s) > 1 && s[0] == '0' && s[1] >= '0' && s[1] <= '9') {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

func buildSheetMarkdown(title string, cols []string, rows []sheetIndexedRow, maxRows int) string {
	if maxRows <= 0 {
		maxRows = 40
	}
	limit := len(rows)
	if limit > maxRows {
		limit = maxRows
	}
	esc := func(s string) string {
		s = strings.ReplaceAll(s, "|", `\|`)
		s = strings.ReplaceAll(s, "\r\n", " ")
		s = strings.ReplaceAll(s, "\n", " ")
		return s
	}
	var b strings.Builder
	fmt.Fprintf(&b, "表格 `%s`（共 %d 行", title, len(rows))
	if limit < len(rows) {
		fmt.Fprintf(&b, "，附前 %d 行", limit)
	}
	b.WriteString("）：\n\n| ")
	for i, col := range cols {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(esc(col))
	}
	b.WriteString(" |\n| ")
	for i := range cols {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString("---")
	}
	b.WriteString(" |\n")
	for _, r := range rows[:limit] {
		b.WriteString("| ")
		for i := range cols {
			if i > 0 {
				b.WriteString(" | ")
			}
			if i < len(r.cells) {
				b.WriteString(esc(r.cells[i]))
			}
		}
		b.WriteString(" |\n")
	}
	return b.String()
}

func formatCompactNumber(v float64) string {
	if math.Abs(v-math.Round(v)) < 1e-6 && math.Abs(v) < 1e14 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	s := fmt.Sprintf("%.2f", v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}

func (st *sheetViewState) ensureProjected(data *api.SheetPreviewResponse, sheet api.SheetTabPreview) {
	if st.cacheDataPtr == data &&
		st.cacheSheetIdx == st.activeSheetIdx &&
		st.cacheQuery == st.searchText &&
		st.cacheSortCol == st.sortCol &&
		st.cacheSortAsc == st.sortAsc {
		return
	}

	colCount := len(sheet.Columns)
	q := strings.ToLower(strings.TrimSpace(st.searchText))
	rows := make([]sheetIndexedRow, 0, len(sheet.Rows))
	for idx, rawRow := range sheet.Rows {
		cells := make([]string, colCount)
		matched := q == ""
		for c := 0; c < colCount; c++ {
			var cellStr string
			if c < len(rawRow) {
				cellStr = sheetCellText(rawRow[c])
			}
			cells[c] = cellStr
			if !matched && strings.Contains(strings.ToLower(cellStr), q) {
				matched = true
			}
		}
		if matched {
			rows = append(rows, sheetIndexedRow{
				rowNum: idx + 1,
				cells:  cells,
				raw:    rawRow,
			})
		}
	}

	if st.sortCol >= 0 && st.sortCol < colCount {
		sc := st.sortCol
		asc := st.sortAsc
		sort.SliceStable(rows, func(i, j int) bool {
			var av, bv any
			if sc < len(rows[i].raw) {
				av = rows[i].raw[sc]
			}
			if sc < len(rows[j].raw) {
				bv = rows[j].raw[sc]
			}
			an, aok := parseSheetFloat(av)
			bn, bok := parseSheetFloat(bv)
			if aok && bok {
				if asc {
					return an < bn
				}
				return an > bn
			}
			as := rows[i].cells[sc]
			bs := rows[j].cells[sc]
			if asc {
				return as < bs
			}
			return as > bs
		})
	}

	// Auto-measure natural column widths from header + up to 60 visible rows.
	colW := make([]float32, colCount)
	totalW := float32(46) // fixed row-number gutter
	sampleN := len(rows)
	if sampleN > 60 {
		sampleN = 60
	}
	for c := 0; c < colCount; c++ {
		maxRunes := len([]rune(sheet.Columns[c]))
		for r := 0; r < sampleN; r++ {
			n := len([]rune(rows[r].cells[c]))
			if n > maxRunes {
				maxRunes = n
			}
		}
		w := float32(maxRunes)*10.5 + 26
		if w < 86 {
			w = 86
		}
		if w > 280 {
			w = 280
		}
		colW[c] = w
		totalW += w
	}

	st.cacheDataPtr = data
	st.cacheSheetIdx = st.activeSheetIdx
	st.cacheQuery = st.searchText
	st.cacheSortCol = st.sortCol
	st.cacheSortAsc = st.sortAsc
	st.cachedRows = rows
	st.cachedColW = colW
	st.cachedTotalW = totalW
	st.cachedStatsCol = -2
	st.cachedStatsTxt = ""
}

func (st *sheetViewState) columnStatsText(sheet api.SheetTabPreview) string {
	if st.selectedCol < 0 || st.selectedCol >= len(sheet.Columns) {
		return ""
	}
	if st.cachedStatsCol == st.selectedCol {
		return st.cachedStatsTxt
	}
	col := st.selectedCol
	nonEmpty := 0
	uniq := make(map[string]struct{}, 32)
	numCnt := 0
	sum := 0.0
	minV := math.Inf(1)
	maxV := math.Inf(-1)
	for _, r := range st.cachedRows {
		if col < len(r.cells) {
			txt := strings.TrimSpace(r.cells[col])
			if txt != "" {
				nonEmpty++
				uniq[txt] = struct{}{}
			}
		}
		if col < len(r.raw) {
			if f, ok := parseSheetFloat(r.raw[col]); ok {
				numCnt++
				sum += f
				if f < minV {
					minV = f
				}
				if f > maxV {
					maxV = f
				}
			}
		}
	}
	colName := sheet.Columns[col]
	if numCnt > 0 {
		st.cachedStatsTxt = fmt.Sprintf("列 %s · 非空 %d · 合计 %s · 均值 %s · 范围 %s~%s",
			colName, nonEmpty,
			formatCompactNumber(sum),
			formatCompactNumber(sum/float64(numCnt)),
			formatCompactNumber(minV),
			formatCompactNumber(maxV),
		)
	} else {
		st.cachedStatsTxt = fmt.Sprintf("列 %s · 非空 %d · 唯一 %d", colName, nonEmpty, len(uniq))
	}
	st.cachedStatsCol = st.selectedCol
	return st.cachedStatsTxt
}

// renderNativeSheetViewer renders .xlsx / .csv / .tsv spreadsheets 100% natively in MyGo
// via GET /api/v1/office/preview/sheet — zero WebView2 RAM, instant open, single sleek bar,
// multi-sheet tabs, instant search & sort, direct "发给对话" Composer handoff, and 1-click
// escalation to the WebView Chart/Pivot studio whenever interactive charts are needed.
func (p *Panel) renderNativeSheetViewer(c *ui.Context, pal theme.Palette, snap panelSnapshot, filePath string, svc ui.Services) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	p.releasePreviewIfActive()

	p.mu.Lock()
	entry := p.sheetCache[filePath]
	loading := p.sheetLoadingMap[filePath]
	requested := p.sheetRequested[filePath]
	p.mu.Unlock()

	if entry == nil && !loading && !requested {
		p.fetchSheetPreview(snap, filePath, svc)
		loading = true
	}

	st := p.sheetStateFor(filePath)
	availW := snap.width
	compact := availW > 0 && availW < 520

	ui.Column(c).
		Key("sidecar-native-sheet-"+filePath).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Background(pal.CardBg).
		Children(func() {
			// Loading state
			if loading && entry == nil {
				ui.Column(c).Grow(1).FillWidth().Center().Gap(10).Children(func() {
					theme.LiveSpinner(c, pal, 20)
					ui.Text(c, "正在解析电子表格…").FontSize(12.5).TextColor(pal.Muted).SingleLine()
				})
				return
			}

			// Error or empty state
			if entry == nil || entry.errMsg != "" || entry.data == nil || len(entry.data.Sheets) == 0 {
				errTxt := "未能读取表格内容"
				if entry != nil && entry.errMsg != "" {
					errTxt = entry.errMsg
				} else if entry != nil && entry.data != nil && len(entry.data.Sheets) == 0 {
					errTxt = "该表格不含任何工作表"
				}
				ui.Column(c).Grow(1).FillWidth().Center().Padding(24).Gap(10).Children(func() {
					if svg := theme.Icon("alert-triangle"); svg != nil {
						ui.Icon(c, svg).FontSize(22).TextColor(pal.Amber)
					}
					ui.Text(c, errTxt).FontSize(12.5).TextColor(pal.Ink).Wrap()
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						retryBtn := compactKeycap(c, pal, "refresh", "重试", "重新解析电子表格", false)
						if retryBtn.Clicked() {
							p.reloadSheetPreview(snap, filePath, svc)
						}
						webBtn := compactKeycap(c, pal, "chart-line", "Web 视图打开", "切换至 Web 表格视图", false)
						if webBtn.Clicked() {
							p.openSheetInWebView(snap, filePath)
							svc.Invalidate()
						}
						openBtn := compactKeycap(c, pal, "external-link", "默认应用", "使用系统 Excel / WPS 打开", false)
						if openBtn.Clicked() {
							p.openInDefaultAppForSnap(snap, fullPath)
						}
					})
				})
				return
			}

			data := entry.data
			if st.activeSheetIdx < 0 || st.activeSheetIdx >= len(data.Sheets) {
				st.activeSheetIdx = 0
			}
			sheet := data.Sheets[st.activeSheetIdx]
			st.ensureProjected(data, sheet)
			rows := st.cachedRows
			colW := st.cachedColW

			// --- Single sleek 38px Braun ET66 Sheet Action Bar ---
			ui.Row(c).
				Key("sidecar-sheet-toolbar").
				Height(38).
				FillWidth().
				Padding(0, 10).
				Gap(6).
				AlignItems(ui.Center).
				Background(pal.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Clip().
				Children(func() {
					// Format & row count pill
					fmtLabel := strings.ToUpper(strings.TrimSpace(data.Format))
					if fmtLabel == "" {
						fmtLabel = "SHEET"
					}
					ui.Box(c).
						Padding(2, 6).
						Radius(5).
						Background(pal.EmeraldSoft).
						Shrink(0).
						Children(func() {
							ui.Text(c, fmtLabel).Font("monospace").FontSize(10).FontWeight(700).TextColor(pal.Emerald).SingleLine()
						})

					rowBadge := fmt.Sprintf("%d/%d 行", len(rows), sheet.TotalRows)
					if sheet.Truncated {
						rowBadge += "·截断"
					}
					ui.Text(c, rowBadge).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Shrink(0)

					// Compact inline search filter
					searchW := float32(150)
					if compact {
						searchW = 104
					}
					ui.Row(c).
						Width(searchW).
						Height(25).
						Padding(0, 7).
						Gap(4).
						AlignItems(ui.Center).
						Radius(6).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Shrink(0).
						Children(func() {
							if svg := theme.Icon("search"); svg != nil {
								ui.Icon(c, svg).FontSize(11.5).TextColor(pal.Subtle).Shrink(0)
							}
							ui.TextInputBase(c.Key("sidecar-sheet-search-"+filePath), &st.searchText).
								Grow(1).
								MinWidth(0).
								FontSize(11.5).
								TextColor(pal.Ink).
								Placeholder("筛选…")
							if st.searchText != "" {
								clr := ui.ButtonBase(c).Size(15, 15).Center().Cursor(ui.CursorPointer).Label("清除筛选").Shrink(0)
								clr.Children(func() {
									if svg := theme.Icon("x"); svg != nil {
										ui.Icon(c, svg).FontSize(10).TextColor(pal.Muted)
									}
								})
								if clr.Clicked() {
									st.searchText = ""
								}
							}
						})

					ui.Spacer(c)

					// Direct native handoff -> MyGo Composer Input!
					sendLabel := "发给对话"
					if compact {
						sendLabel = "分析"
					}
					sendBtn := compactKeycap(c, pal, "send", sendLabel, "将当前筛选结果发送给对话输入框进行 AI 分析", false).Label("发给对话")
					if sendBtn.Clicked() && len(rows) > 0 {
						md := buildSheetMarkdown(pathBase(filePath)+" · "+sheet.Name, sheet.Columns, rows, 40)
						prompt := fmt.Sprintf("请分析以下表格数据（来源：`%s`）：\n\n%s", fullPath, md)
						p.store.Update(func(s *state.State) {
							if strings.TrimSpace(s.Composer.Input) == "" {
								s.Composer.Input = prompt
							} else {
								s.Composer.Input = strings.TrimRight(s.Composer.Input, "\n") + "\n\n" + prompt
							}
						})
						p.store.PushToast("已插入表格数据到对话输入框", state.ToastSuccess, 2500*time.Millisecond)
					}

					// Copy Markdown table
					copyBtn := iconKeycapSized(c, pal, "copy", "复制 Markdown 表格", "复制当前表格为 Markdown", false, 24)
					if copyBtn.Clicked() && len(rows) > 0 {
						md := buildSheetMarkdown(pathBase(filePath)+" · "+sheet.Name, sheet.Columns, rows, 100)
						svc.WriteClipboard(md)
						p.store.PushToast("已复制 Markdown 表格", state.ToastSuccess, 2*time.Second)
					}
				})

			// --- Main Virtualized Spreadsheet Grid (Sticky Header + Horizontal & Vertical Scroll) ---
			tableW := st.cachedTotalW
			if tableW < snap.width-12 {
				tableW = snap.width - 12
			}
			ui.ScrollHorizontal(c).
				Key("sidecar-sheet-hscroll-"+filePath).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).
						Width(tableW).
						FillHeight().
						MinHeight(0).
						Children(func() {
							// Sticky Column Header Row
							ui.Row(c).
								Key("sidecar-sheet-col-header").
								Height(30).
								Width(tableW).
								Background(pal.SidebarBg).
								BorderWidth(0, 0, 1, 0).
								BorderColor(pal.BorderStrong).
								AlignItems(ui.Center).
								Shrink(0).
								Children(func() {
									// Row number corner cell
									ui.Box(c).
										Width(46).
										FillHeight().
										Center().
										BorderWidth(0, 1, 0, 0).
										BorderColor(pal.Border).
										Shrink(0).
										Children(func() {
											ui.Text(c, "#").Font("monospace").FontSize(10.5).FontWeight(650).TextColor(pal.Subtle).SingleLine()
										})

									for colIdx, colName := range sheet.Columns {
										cIdx := colIdx
										w := colW[cIdx]
										isSorted := st.sortCol == cIdx
										isSel := st.selectedCol == cIdx
										bg := ui.Color{}
										txtCol := pal.Ink
										if isSel || isSorted {
											bg = pal.SelectedBg
											txtCol = pal.Orange
										}
										hdrCell := ui.Row(c).
											Key(fmt.Sprintf("sheet-hdr-%d-%d", st.activeSheetIdx, cIdx)).
											Width(w).
											FillHeight().
											Padding(0, 8).
											Gap(4).
											AlignItems(ui.Center).
											Background(bg).
											BorderWidth(0, 1, 0, 0).
											BorderColor(pal.Border).
											Cursor(ui.CursorPointer).
											Tooltip("点击按「" + colName + "」列排序并查看统计").
											Shrink(0)
										if !isSel && !isSorted && hdrCell.Hovered() {
											hdrCell.Background(pal.CardHover)
										}
										hdrCell.Children(func() {
											ui.Text(c, colName).
												FontSize(11.5).
												FontWeight(650).
												TextColor(txtCol).
												SingleLine().
												Ellipsis("…").
												Grow(1).
												MinWidth(0)
											if isSorted {
												arrow := "chevron-up"
												if !st.sortAsc {
													arrow = "chevron-down"
												}
												if svg := theme.Icon(arrow); svg != nil {
													ui.Icon(c, svg).FontSize(11).TextColor(pal.Orange).Shrink(0)
												}
											}
										})
										if hdrCell.Clicked() {
											st.selectedCol = cIdx
											if st.sortCol == cIdx {
												if st.sortAsc {
													st.sortAsc = false
												} else {
													st.sortCol = -1
												}
											} else {
												st.sortCol = cIdx
												st.sortAsc = true
											}
										}
									}
								})

							// Virtualized Data Rows
							if len(rows) == 0 {
								ui.Column(c).Grow(1).Width(tableW).Center().Children(func() {
									ui.Text(c, "没有匹配当前筛选条件的数据行").FontSize(12).TextColor(pal.Muted).SingleLine()
								})
							} else {
								ui.List(c.Key(fmt.Sprintf("sheet-rows-%s-%d", filePath, st.activeSheetIdx)), &st.listState, len(rows), func(i int) {
									r := rows[i]
									rowBg := pal.CardBg
									if i%2 == 1 {
										rowBg = pal.CardActive
									}
									ui.Row(c).
										Height(29).
										Width(tableW).
										Background(rowBg).
										BorderWidth(0, 0, 1, 0).
										BorderColor(pal.Border.Alpha(0.65)).
										AlignItems(ui.Center).
										Children(func() {
											// Row index cell
											ui.Box(c).
												Width(46).
												FillHeight().
												Center().
												Background(pal.SidebarBg.Alpha(0.45)).
												BorderWidth(0, 1, 0, 0).
												BorderColor(pal.Border.Alpha(0.75)).
												Shrink(0).
												Children(func() {
													ui.Text(c, strconv.Itoa(r.rowNum)).
														Font("monospace").
														FontSize(10.5).
														TextColor(pal.Subtle).
														SingleLine()
												})

											for colIdx := range sheet.Columns {
												w := colW[colIdx]
												val := ""
												if colIdx < len(r.cells) {
													val = r.cells[colIdx]
												}
												isNum := false
												if colIdx < len(r.raw) {
													_, isNum = parseSheetFloat(r.raw[colIdx])
												}
												cellBg := ui.Color{}
												if st.selectedCol == colIdx {
													cellBg = pal.OrangeSoft.Alpha(0.35)
												}
												cell := ui.Row(c).
													Width(w).
													FillHeight().
													Padding(0, 8).
													AlignItems(ui.Center).
													Background(cellBg).
													BorderWidth(0, 1, 0, 0).
													BorderColor(pal.Border.Alpha(0.55)).
													Shrink(0)
												if val != "" {
													cell.Tooltip(val).Cursor(ui.CursorPointer)
												}
												if isNum {
													cell.Justify(ui.End)
												}
												cell.Children(func() {
													t := ui.Text(c, val).
														FontSize(12).
														TextColor(pal.Ink).
														SingleLine().
														Ellipsis("…")
													if isNum {
														t.Font("monospace")
													}
												})
												if val != "" && cell.Clicked() {
													svc.WriteClipboard(val)
													p.store.PushToast("已复制单元格内容", state.ToastSuccess, 1600*time.Millisecond)
												}
											}
										})
								}).Fill().Grow(1).MinHeight(0)
							}
						})
				})

			// --- Bottom Multi-Sheet Tab Strip + Column Quick Stats ---
			ui.Row(c).
				Key("sidecar-sheet-footer").
				Height(32).
				FillWidth().
				Padding(0, 8).
				Gap(8).
				AlignItems(ui.Center).
				Background(pal.SidebarBg).
				BorderWidth(1, 0, 0, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Clip().
				Children(func() {
					ui.ScrollHorizontal(c).
						Key("sidecar-sheet-tabs-scroll").
						Scrollbars(false).
						Grow(1).
						Shrink(1).
						MinWidth(0).
						Height(30).
						Children(func() {
							ui.Row(c).Height(30).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
								for idx, sh := range data.Sheets {
									sIdx := idx
									active := sIdx == st.activeSheetIdx
									bg := ui.Color{}
									border := ui.Transparent
									fg := pal.Muted
									fw := 500
									if active {
										bg = pal.CardBg
										border = pal.BorderStrong
										fg = pal.Blue
										fw = 650
									}
									lbl := fmt.Sprintf("%s (%d)", sh.Name, sh.TotalRows)
									tabBtn := ui.Row(c).
										Key(fmt.Sprintf("sheet-tab-%d", sIdx)).
										Height(23).
										Padding(0, 8).
										Radius(6).
										AlignItems(ui.Center).
										Background(bg).
										Border(1, border).
										Cursor(ui.CursorPointer).
										Label(sh.Name).
										Shrink(0)
									if !active && tabBtn.Hovered() {
										tabBtn.Background(pal.CardHover)
										fg = pal.Ink
									}
									tabBtn.Children(func() {
										ui.Text(c, lbl).FontSize(11).FontWeight(fw).TextColor(fg).SingleLine()
									})
									if tabBtn.Clicked() && sIdx != st.activeSheetIdx {
										st.activeSheetIdx = sIdx
										st.searchText = ""
										st.sortCol = -1
										st.selectedCol = -1
										st.cacheDataPtr = nil
									}
								}
							})
						})

					statsTxt := st.columnStatsText(sheet)
					if statsTxt == "" {
						statsTxt = "点击列头排序与统计"
					}
					ui.Text(c, statsTxt).
						FontSize(10.5).
						TextColor(pal.Muted).
						SingleLine().
						Ellipsis("…").
						Shrink(0)
				})
		})
}
