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

	"github.com/egoist/mygo/style"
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
	searchText     *ui.Signal[string]
	sortCol        int // -1 = none
	sortAsc        bool
	selectedCol    int // -1 = none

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

func (st *sheetViewState) searchSig() *ui.Signal[string] {
	if st.searchText == nil {
		st.searchText = ui.NewSignal("").OwnedWrite()
	}
	return st.searchText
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
			searchText:     ui.NewSignal("").OwnedWrite(),
			sortCol:        -1,
			selectedCol:    -1,
			cachedStatsCol: -2,
		}
		p.sheetStates[filePath] = st
	}
	_ = st.searchSig()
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
	p.localRev().Notify()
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

func (p *Panel) fetchSheetPreview(snap panelSnapshot, filePath string) {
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
	p.localRev().Notify()

	if !p.canFetch() {
		p.mu.Lock()
		delete(p.sheetLoadingMap, filePath)
		if p.sheetCache == nil {
			p.sheetCache = make(map[string]*sidecarSheetEntry)
		}
		p.sheetCache[filePath] = &sidecarSheetEntry{errMsg: "未连接后端服务，无法解析电子表格"}
		p.mu.Unlock()
		p.localRev().Notify()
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
		p.localRev().Notify()
	}()
}

func (p *Panel) reloadSheetPreview(snap panelSnapshot, filePath string) {
	p.mu.Lock()
	delete(p.sheetCache, filePath)
	delete(p.sheetRequested, filePath)
	p.mu.Unlock()
	if st := p.sheetStates[filePath]; st != nil {
		st.cacheDataPtr = nil
	}
	p.fetchSheetPreview(snap, filePath)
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
	query := st.searchSig().Peek()
	if st.cacheDataPtr == data &&
		st.cacheSheetIdx == st.activeSheetIdx &&
		st.cacheQuery == query &&
		st.cacheSortCol == st.sortCol &&
		st.cacheSortAsc == st.sortAsc {
		return
	}

	colCount := len(sheet.Columns)
	q := strings.ToLower(strings.TrimSpace(query))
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
	st.cacheQuery = query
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

type sheetLoadKey struct {
	state   string // "loading" | "error" | "ready"
	errMsg  string
	dataPtr *api.SheetPreviewResponse
}

// renderNativeSheetViewer renders .xlsx / .csv / .tsv spreadsheets 100% natively in MyGo
// via GET /api/v1/office/preview/sheet — zero WebView2 RAM, instant open, single sleek bar,
// multi-sheet tabs, instant search & sort, direct "发给对话" Composer handoff, and 1-click
// escalation to the WebView Chart/Pivot studio whenever interactive charts are needed.
func (p *Panel) renderNativeSheetViewer(filePath string, c *ui.Context) {
	p.releasePreviewIfActive()
	st := p.sheetStateFor(filePath)

	// Trigger sheet preview fetch off-build when uncached & unrequested.
	ui.Watch(func() uint64 {
		_ = p.store.ActiveSessionSig().Get()
		return p.localRev().Sig().Get()
	}, func(_, _ uint64) {
		p.mu.Lock()
		entry := p.sheetCache[filePath]
		loading := p.sheetLoadingMap[filePath]
		requested := p.sheetRequested[filePath]
		p.mu.Unlock()
		if entry == nil && !loading && !requested {
			p.fetchSheetPreview(p.snapshot(), filePath)
		}
	})

	loadKeyMemo := ui.NewMemo(func() sheetLoadKey {
		p.localRev().Track()
		p.mu.Lock()
		entry := p.sheetCache[filePath]
		loading := p.sheetLoadingMap[filePath]
		p.mu.Unlock()

		if loading && entry == nil {
			return sheetLoadKey{state: "loading"}
		}
		if entry == nil || entry.errMsg != "" || entry.data == nil || len(entry.data.Sheets) == 0 {
			errTxt := "未能读取表格内容"
			if entry != nil && entry.errMsg != "" {
				errTxt = entry.errMsg
			} else if entry != nil && entry.data != nil && len(entry.data.Sheets) == 0 {
				errTxt = "该表格不含任何工作表"
			}
			return sheetLoadKey{state: "error", errMsg: errTxt}
		}
		return sheetLoadKey{state: "ready", dataPtr: entry.data}
	})

	cardBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }

	ui.Column().
		Key("sidecar-native-sheet-"+filePath).
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Background(cardBgFn)).
		Children(func() {
			ui.DynamicOn(loadKeyMemo.Get, func(lk sheetLoadKey) {
				switch lk.state {
				case "loading":
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
							theme.LiveSpinner(pal, 20)
							ui.Text("正在解析电子表格…").Style(style.FontSize(12.5), style.TextColor(pal.Muted), style.SingleLine(true))
						})
					})

				case "error":
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						snap := p.snapshot()
						fullPath := resolveFullPath(snap.workspace, filePath)
						ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24), style.Gap(10)).Children(func() {
							if svg := theme.Icon("alert-triangle"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Amber))
							}
							ui.Text(lk.errMsg).Style(style.FontSize(12.5), style.TextColor(pal.Ink))
							ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
								retryBtn := compactKeycap(pal, "refresh", "重试", "重新解析电子表格", false)
								retryBtn.OnClick(func() {
									p.reloadSheetPreview(snap, filePath)
								})
								webBtn := compactKeycap(pal, "chart-line", "Web 视图打开", "切换至 Web 表格视图", false)
								webBtn.OnClick(func() {
									p.openSheetInWebView(snap, filePath)
								})
								openBtn := compactKeycap(pal, "external-link", "默认应用", "使用系统 Excel / WPS 打开", false)
								openBtn.OnClick(func() {
									p.openInDefaultAppForSnap(snap, fullPath)
								})
							})
						})
					})

				case "ready":
					p.renderReadySheetView(lk.dataPtr, st, filePath, c)
				}
			})
		})
}

func (p *Panel) renderReadySheetView(data *api.SheetPreviewResponse, st *sheetViewState, filePath string, c *ui.Context) {
	compactMemo := ui.NewMemo(func() bool {
		w := p.trackedSidecar().Width
		return w > 0 && w < 520
	})

	cardActiveFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardActive }
	borderFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Border }
	cardBgFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).CardBg }
	emeraldSoftFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).EmeraldSoft }
	emeraldFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Emerald }
	mutedFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Muted }
	subtleFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Subtle }
	inkFn := func() style.Color { return theme.For(p.store.DarkSig().Get()).Ink }

	fmtLabel := strings.ToUpper(strings.TrimSpace(data.Format))
	if fmtLabel == "" {
		fmtLabel = "SHEET"
	}

	activeSheet := func() api.SheetTabPreview {
		if st.activeSheetIdx < 0 || st.activeSheetIdx >= len(data.Sheets) {
			st.activeSheetIdx = 0
		}
		return data.Sheets[st.activeSheetIdx]
	}

	// --- 1. Persistent Single sleek 38px Braun ET66 Sheet Action Bar (keeps search input focused!) ---
	searchWidthFn := func() style.Length {
		if compactMemo.Get() {
			return style.Px(104)
		}
		return style.Px(150)
	}
	rowBadgeFn := func() string {
		_ = st.searchSig().Get()
		p.localRev().Track()
		sheet := activeSheet()
		st.ensureProjected(data, sheet)
		badge := fmt.Sprintf("%d/%d 行", len(st.cachedRows), sheet.TotalRows)
		if sheet.Truncated {
			badge += "·截断"
		}
		return badge
	}

	ui.Row().
		Key("sidecar-sheet-toolbar").
		Style(style.Height(38), style.Width(style.Fill), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Background(cardActiveFn), style.BorderColor(borderFn), style.NoShrink(true), style.Overflow(style.Clip), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Format & row count pill
			ui.Box().
				Style(style.Padding(2, 6), style.Radius(5), style.Background(emeraldSoftFn), style.NoShrink(true)).
				Children(func() {
					ui.Text(fmtLabel).Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(emeraldFn), style.SingleLine(true))
				})

			ui.Text(rowBadgeFn).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(mutedFn), style.SingleLine(true), style.NoShrink(true))

			// Compact inline search filter (stays mounted while typing!)
			ui.Row().
				Style(style.Width(searchWidthFn), style.Height(25), style.Padding(0, 7), style.Gap(4), style.Align(style.Center), style.Radius(6), style.Background(cardBgFn), style.BorderWidth(1), style.BorderColor(borderFn), style.NoShrink(true)).
				Children(func() {
					if svg := theme.Icon("search"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(11.5), style.TextColor(subtleFn), style.NoShrink(true))
					}
					ui.TextInputBase(st.searchSig()).
						Placeholder("筛选…").
						Key("sidecar-sheet-search-"+filePath).
						Style(style.Grow(1), style.MinWidth(0), style.FontSize(11.5), style.TextColor(inkFn))

					ui.Show(func() bool { return st.searchSig().Get() != "" }, func() {
						clr := ui.ButtonBase().
							Style(style.Width(15), style.Height(15), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label("清除筛选")
						clr.Children(func() {
							if svg := theme.Icon("x"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(10), style.TextColor(mutedFn))
							}
						})
						clr.OnClick(func() {
							st.searchSig().Set("")
						})
					})
				})

			ui.Spacer()

			// Direct native handoff & Copy Markdown actions
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				compact := compactMemo.Get()
				sendLabel := "发给对话"
				if compact {
					sendLabel = "分析"
				}
				sendBtn := compactKeycap(pal, "send", sendLabel, "将当前筛选结果发送给对话输入框进行 AI 分析", false).Label("发给对话")
				sendBtn.OnClick(func() {
					sheet := activeSheet()
					st.ensureProjected(data, sheet)
					if len(st.cachedRows) == 0 {
						return
					}
					snap := p.snapshot()
					fullPath := resolveFullPath(snap.workspace, filePath)
					md := buildSheetMarkdown(pathBase(filePath)+" · "+sheet.Name, sheet.Columns, st.cachedRows, 40)
					prompt := fmt.Sprintf("请分析以下表格数据（来源：`%s`）：\n\n%s", fullPath, md)
					p.store.Update(func(s *state.State) {
						if strings.TrimSpace(s.Composer.Input) == "" {
							s.Composer.Input = prompt
						} else {
							s.Composer.Input = strings.TrimRight(s.Composer.Input, "\n") + "\n\n" + prompt
						}
					})
					p.store.PushToast("已插入表格数据到对话输入框", state.ToastSuccess, 2500*time.Millisecond)
				})

				copyBtn := iconKeycapSized(pal, "copy", "复制 Markdown 表格", "复制当前表格为 Markdown", false, 24)
				copyBtn.OnClick(func() {
					sheet := activeSheet()
					st.ensureProjected(data, sheet)
					if len(st.cachedRows) == 0 {
						return
					}
					md := buildSheetMarkdown(pathBase(filePath)+" · "+sheet.Name, sheet.Columns, st.cachedRows, 100)
					writeClipboard(c, md)
					p.store.PushToast("已复制 Markdown 表格", state.ToastSuccess, 2*time.Second)
				})
			})
		})

	// --- 2. Main Virtualized Spreadsheet Grid (Sticky Header + Horizontal & Vertical Scroll) ---
	ui.Dynamic(func() {
		pal := theme.For(p.store.DarkSig().Get())
		sc := p.trackedSidecar()
		_ = st.searchSig().Get()
		p.localRev().Track()

		sheet := activeSheet()
		st.ensureProjected(data, sheet)
		rows := st.cachedRows
		colW := st.cachedColW

		availW := sc.Width
		if availW <= 0 {
			availW = theme.SidecarDefaultWidth
		}
		tableW := st.cachedTotalW
		if tableW < availW-12 {
			tableW = availW - 12
		}

		ui.ScrollView().
			Key("sidecar-sheet-hscroll-"+filePath).
			Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
			Children(func() {
				ui.Column().
					Style(style.Width(tableW), style.Height(style.Fill), style.MinHeight(0)).
					Children(func() {
						// Sticky Column Header Row
						ui.Row().
							Key("sidecar-sheet-col-header").
							Style(style.Height(30), style.Width(tableW), style.Background(pal.SidebarBg), style.BorderColor(pal.BorderStrong), style.Align(style.Center), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
							Children(func() {
								// Row number corner cell
								ui.Box().
									Style(style.Width(46), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 1, 0, 0)).
									Children(func() {
										ui.Text("#").Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(650), style.TextColor(pal.Subtle), style.SingleLine(true))
									})

								for colIdx, colName := range sheet.Columns {
									cIdx := colIdx
									w := colW[cIdx]
									isSorted := st.sortCol == cIdx
									isSel := st.selectedCol == cIdx
									bg := style.Transparent
									txtCol := pal.Ink
									if isSel || isSorted {
										bg = pal.SelectedBg
										txtCol = pal.Orange
									}
									hdrAttrs := []style.Attr{
										style.Width(w), style.Height(style.Fill), style.Padding(0, 8), style.Gap(4),
										style.Align(style.Center), style.Background(bg), style.BorderColor(pal.Border),
										style.Cursor(style.CursorPointer), style.NoShrink(true), style.BorderWidth(0, 1, 0, 0),
									}
									if !isSel && !isSorted {
										hdrAttrs = append(hdrAttrs, style.Hover(style.Background(pal.CardHover)))
									}
									hdrCell := ui.Row().
										Key(fmt.Sprintf("sheet-hdr-%d-%d", st.activeSheetIdx, cIdx)).
										Style(hdrAttrs...).
										Tooltip("点击按「" + colName + "」列排序并查看统计")
									hdrCell.Children(func() {
										ui.Text(colName).
											Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(txtCol), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
										if isSorted {
											arrow := "chevron-up"
											if !st.sortAsc {
												arrow = "chevron-down"
											}
											if svg := theme.Icon(arrow); svg != nil {
												ui.Icon(svg).Style(style.FontSize(11), style.TextColor(pal.Orange), style.NoShrink(true))
											}
										}
									})
									hdrCell.OnClick(func() {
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
										p.localRev().Bump()
									})
								}
							})

						// Virtualized Data Rows
						if len(rows) == 0 {
							ui.Column().Style(style.Grow(1), style.Width(tableW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Text("没有匹配当前筛选条件的数据行").Style(style.FontSize(12), style.TextColor(pal.Muted), style.SingleLine(true))
							})
						} else {
							selectedCol := st.selectedCol
							cols := sheet.Columns
							ui.List(rows, func(r sheetIndexedRow) int { return r.rowNum }, func(r sheetIndexedRow, lr ui.ListRow) {
								rowBgFn := func() style.Color {
									if lr.Index()%2 == 1 {
										return pal.CardActive
									}
									return pal.CardBg
								}
								ui.Row().
									Style(style.Height(29), style.Width(tableW), style.Background(rowBgFn), style.BorderColor(pal.Border.Alpha(0.65)), style.Align(style.Center), style.BorderWidth(0, 0, 1, 0)).
									Children(func() {
										// Row index cell
										ui.Box().
											Style(style.Width(46), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(pal.SidebarBg.Alpha(0.45)), style.BorderColor(pal.Border.Alpha(0.75)), style.NoShrink(true), style.BorderWidth(0, 1, 0, 0)).
											Children(func() {
												ui.Text(strconv.Itoa(r.rowNum)).
													Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true))
											})

										for colIdx := range cols {
											w := colW[colIdx]
											val := ""
											if colIdx < len(r.cells) {
												val = r.cells[colIdx]
											}
											isNum := false
											if colIdx < len(r.raw) {
												_, isNum = parseSheetFloat(r.raw[colIdx])
											}
											cellAttrs := []style.Attr{
												style.Width(w), style.Height(style.Fill), style.Padding(0, 8),
												style.Align(style.Center), style.BorderColor(pal.Border.Alpha(0.55)),
												style.NoShrink(true), style.BorderWidth(0, 1, 0, 0),
											}
											if selectedCol == colIdx {
												cellAttrs = append(cellAttrs, style.Background(pal.OrangeSoft.Alpha(0.35)))
											}
											if val != "" {
												cellAttrs = append(cellAttrs, style.Cursor(style.CursorPointer))
											}
											if isNum {
												cellAttrs = append(cellAttrs, style.Justify(style.End))
											}
											cell := ui.Row().Style(cellAttrs...)
											if val != "" {
												cell.Tooltip(val)
												cellVal := val
												cell.OnClick(func() {
													writeClipboard(c, cellVal)
													p.store.PushToast("已复制单元格内容", state.ToastSuccess, 1600*time.Millisecond)
												})
											}
											cell.Children(func() {
												txtAttrs := []style.Attr{
													style.FontSize(12), style.TextColor(pal.Ink),
													style.SingleLine(true), style.Ellipsis("…"),
												}
												if isNum {
													txtAttrs = append(txtAttrs, style.Font("monospace"))
												}
												ui.Text(val).Style(txtAttrs...)
											})
										}
									})
							}).RowHeight(29).
								Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.MinHeight(0)).
								Key(fmt.Sprintf("sheet-rows-%s-%d", filePath, st.activeSheetIdx))
						}
					})
			})
	})

	// --- 3. Bottom Multi-Sheet Tab Strip + Column Quick Stats (reactive) ---
	ui.Dynamic(func() {
		pal := theme.For(p.store.DarkSig().Get())
		_ = st.searchSig().Get()
		p.localRev().Track()

		sheet := activeSheet()
		st.ensureProjected(data, sheet)

		ui.Row().
			Key("sidecar-sheet-footer").
			Style(style.Height(32), style.Width(style.Fill), style.Padding(0, 8), style.Gap(8), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.Overflow(style.Clip), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				ui.ScrollView().
					Key("sidecar-sheet-tabs-scroll").
					Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(30)).
					Scrollbars(false).
					Children(func() {
						ui.Row().Style(style.Height(30), style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							for idx, sh := range data.Sheets {
								sIdx := idx
								active := sIdx == st.activeSheetIdx
								bg := style.Transparent
								border := style.Transparent
								fg := pal.Muted
								fw := 500
								if active {
									bg = pal.CardBg
									border = pal.BorderStrong
									fg = pal.Blue
									fw = 650
								}
								tabAttrs := []style.Attr{
									style.Height(23), style.Padding(0, 8), style.Radius(6),
									style.Align(style.Center), style.Background(bg),
									style.BorderWidth(1), style.BorderColor(border),
									style.Cursor(style.CursorPointer), style.NoShrink(true),
								}
								if !active {
									tabAttrs = append(tabAttrs, style.Hover(style.Background(pal.CardHover)))
								}
								lbl := fmt.Sprintf("%s (%d)", sh.Name, sh.TotalRows)
								tabBtn := ui.Row().
									Key(fmt.Sprintf("sheet-tab-%d", sIdx)).
									Style(tabAttrs...).
									Label(sh.Name)
								tabBtn.Children(func() {
									ui.Text(lbl).Style(style.FontSize(11), style.FontWeight(style.Weight(fw)), style.TextColor(fg), style.SingleLine(true))
								})
								tabBtn.OnClick(func() {
									if sIdx != st.activeSheetIdx {
										st.activeSheetIdx = sIdx
										st.searchSig().Set("")
										st.sortCol = -1
										st.selectedCol = -1
										st.cacheDataPtr = nil
										p.localRev().Bump()
									}
								})
							}
						})
					})

				statsTxt := st.columnStatsText(sheet)
				if statsTxt == "" {
					statsTxt = "点击列头排序与统计"
				}
				ui.Text(statsTxt).
					Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true))
			})
	})
}
