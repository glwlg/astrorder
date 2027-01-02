package sidecar

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestSidecarNativeSheetViewerAndWebViewEscalation(t *testing.T) {
	sheetResp := api.SheetPreviewResponse{
		Path:     "/ws/docs/灾备计划.xlsx",
		Name:     "灾备计划.xlsx",
		Format:   "xlsx",
		Encoding: "UTF-8",
		Sheets: []api.SheetTabPreview{
			{
				Name:      "事项计划",
				Columns:   []string{"序号", "所属系统", "建设阶段", "预算万元"},
				TotalRows: 3,
				TotalCols: 4,
				Rows: [][]any{
					{1, "数据中台", "前置准备", 120},
					{2, "容器管理平台", "方案评审", 280},
					{3, "数据管理系统", "基线摸底", 90},
				},
			},
			{
				Name:      "前置卡点",
				Columns:   []string{"系统", "卡点说明"},
				TotalRows: 1,
				TotalCols: 2,
				Rows: [][]any{
					{"可信数据空间", "待主空间方案闭环"},
				},
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/office/preview/sheet":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(sheetResp)
		case "/api/v1/files/raw":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><html><body><h1>Demo HTML</h1></body></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = "docs/灾备计划.xlsx"
	})
	panel.OpenTab(state.SidecarPreview)

	tt := makePanelTester(t, store, panel, 980, 760)
	waitUntil(t, tt, store, "native sheet viewer rendered", func() bool {
		return tt.HasText("灾备计划.xlsx") && tt.HasText("容器管理平台") && tt.HasText("事项计划 (3)")
	})

	// 1. Real filename shown in Sidecar tab pill (NOT generic "浏览器 / 预览") & zero WebView2 spawned!
	if tt.HasText("浏览器 / 预览") {
		t.Fatalf("expected real filename on Sidecar tab pill instead of generic 浏览器 / 预览; texts=%v", tt.Texts())
	}
	panel.mu.Lock()
	webActive := panel.previewActive
	panel.mu.Unlock()
	if webActive {
		t.Fatal("expected previewActive == false when rendering Excel natively in MyGo")
	}

	// 2. Click column header to trigger sort + column quick stats.
	if err := tt.Click("预算万元"); err != nil {
		t.Fatalf("click column header 预算万元: %v", err)
	}
	tt.Frame()
	if !tt.HasText("合计 490") {
		t.Fatalf("expected numeric column quick stats (合计 490), texts=%v", tt.Texts())
	}

	// 3. Direct native "发给对话" handoff injects Markdown table straight into Store.Composer.Input!
	if err := tt.Click("发给对话"); err != nil {
		t.Fatalf("click 发给对话: %v", err)
	}
	tt.Frame()
	var compInput string
	store.Read(func(st *state.State) { compInput = st.Composer.Input })
	if !strings.Contains(compInput, "| 序号 | 所属系统 | 建设阶段 | 预算万元 |") || !strings.Contains(compInput, "容器管理平台") {
		t.Fatalf("expected native Composer Markdown injection, got %q", compInput)
	}

	// 4. Switch to second Excel sheet tab ("前置卡点").
	if err := tt.Click("前置卡点"); err != nil {
		t.Fatalf("click second sheet tab 前置卡点: %v", err)
	}
	tt.Frame()
	if !tt.HasText("待主空间方案闭环") {
		t.Fatalf("expected second sheet row after tab switch; texts=%v", tt.Texts())
	}

	// 5. Top-bar mode switcher + external open buttons stay 100% stationary (zero jumping / zero duplicates)
	//    across 原生表 <-> 图表/透视 mode switches!
	chartBtnCount := 0
	for _, info := range tt.AccessAll() {
		if info.Name == "图表/透视" {
			chartBtnCount++
		}
	}
	if chartBtnCount != 1 {
		t.Fatalf("expected exactly 1 stationary 图表/透视 button (no duplicate in sub-toolbar), got %d; access=%+v", chartBtnCount, tt.AccessAll())
	}
	sheetBtnBefore, ok1 := tt.Find("原生表")
	chartBtnBefore, ok2 := tt.Find("图表/透视")
	openBtnBefore, ok3 := tt.Find("Excel 打开")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("expected stationary header controls 原生表/图表/透视/Excel 打开 in native sheet mode (found=%v,%v,%v)", ok1, ok2, ok3)
	}

	if err := tt.Click("图表/透视"); err != nil {
		t.Fatalf("click 图表/透视: %v", err)
	}
	tt.Frame()
	panel.mu.Lock()
	webActiveAfterSwitch := panel.previewActive
	panel.mu.Unlock()
	if !webActiveAfterSwitch {
		t.Fatal("expected previewActive == true after escalating to 图表/透视 WebView mode")
	}
	sheetBtnAfter, ok1b := tt.Find("原生表")
	chartBtnAfter, ok2b := tt.Find("图表/透视")
	openBtnAfter, ok3b := tt.Find("Excel 打开")
	if !ok1b || !ok2b || !ok3b {
		t.Fatalf("expected stationary header controls 原生表/图表/透视/Excel 打开 in chart/pivot mode (found=%v,%v,%v)", ok1b, ok2b, ok3b)
	}
	if sheetBtnBefore != sheetBtnAfter || chartBtnBefore != chartBtnAfter || openBtnBefore != openBtnAfter {
		t.Fatalf("header controls jumped across mode switch! before=(%v, %v, %v) after=(%v, %v, %v)",
			sheetBtnBefore, chartBtnBefore, openBtnBefore, sheetBtnAfter, chartBtnAfter, openBtnAfter)
	}
	if err := tt.Click("原生表"); err != nil {
		t.Fatalf("click 原生表: %v", err)
	}
	tt.Frame()
	panel.mu.Lock()
	webActiveAfterBack := panel.previewActive
	panel.mu.Unlock()
	if webActiveAfterBack {
		t.Fatal("expected previewActive == false immediately after returning to 原生表")
	}
	if !tt.HasText("待主空间方案闭环") {
		t.Fatalf("expected native sheet restored after clicking 原生表; texts=%v", tt.Texts())
	}
}

func TestSidecarWideSplitToggleAndHTMLSourceMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/files/raw" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><html><body><h1>Hello Direct HTML</h1></body></html>"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	store := newSeededStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	// Simulate a 1920px Workbench split (1584px split, up to 1224px Sidecar leaving 360px Chat).
	panel.SetViewportSplitBounds(1584, 1224)
	store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = "docs/landing.html"
	})
	panel.OpenTab(state.SidecarPreview)

	tt := makePanelTester(t, store, panel, 1584, 900)
	tt.Frame()

	// 1. HTML spec points directly to /api/v1/files/raw (zero React SPA, zero double iframe) & shows filename.
	spec, ok := panel.PreviewSpec()
	if !ok || spec.Kind != plugins_host.KindHTML || !strings.HasPrefix(spec.TargetURL, "/api/v1/files/raw?") {
		t.Fatalf("expected direct /api/v1/files/raw HTML spec, got ok=%v spec=%+v", ok, spec)
	}
	if !tt.HasText("landing.html") || tt.HasText("浏览器 / 预览") {
		t.Fatalf("expected landing.html tab label without generic 浏览器 / 预览; texts=%v", tt.Texts())
	}

	// 2. Toggle 源码 -> releases WebView2 and displays native editable HTML source!
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("click HTML 源码 toggle: %v", err)
	}
	waitUntil(t, tt, store, "HTML source loaded", func() bool {
		return strings.Contains(panel.CodeContent(), "Hello Direct HTML")
	})
	panel.mu.Lock()
	webActiveInSrc := panel.previewActive
	panel.mu.Unlock()
	if webActiveInSrc {
		t.Fatal("expected WebView2 released while inspecting HTML source natively")
	}

	// 3. Toggle 宽屏 button -> expands Sidecar well beyond old 860px ceiling, then restores!
	if err := tt.Click("切换侧边栏宽屏"); err != nil {
		t.Fatalf("click 切换侧边栏宽屏: %v", err)
	}
	tt.Frame()
	var wideW float32
	store.Read(func(st *state.State) { wideW = st.Sidecar.Width })
	if wideW <= 950 || wideW > 1224 {
		t.Fatalf("expected wide Sidecar width in (950, 1224], got %.1f", wideW)
	}
	if err := tt.Click("切换侧边栏宽屏"); err != nil {
		t.Fatalf("click 切换侧边栏宽屏 second time: %v", err)
	}
	tt.Frame()
	var restoredW float32
	store.Read(func(st *state.State) { restoredW = st.Sidecar.Width })
	if restoredW >= wideW-100 || restoredW < theme.SidecarDefaultWidth {
		t.Fatalf("expected balanced Sidecar width restored below wide %.1f, got %.1f", wideW, restoredW)
	}
}

func TestSidecarKnownBinaryExeNeverRendersStaleCodeOrFetchesText(t *testing.T) {
	rawFetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/files/raw" {
			rawFetches++
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("MZ\x90\x00\x03\x00\x00\x00"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	store := newSeededStore()
	// Simulate stale content from a previously opened code file in store!
	store.Update(func(st *state.State) {
		st.Sidecar.SelectedFilePath = "/ws/frontend/src/app/App.test.tsx"
		st.Sidecar.SelectedFileContent = "import { QueryClient } from '@tanstack/react-query'"
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)
	defer panel.Release()

	// Now open an .exe binary — must NEVER show stale App.test.tsx text AND must NEVER fetch raw text!
	panel.OpenFile("/ws/astrorder-mygo/dist/Astrorder.exe")

	tt := makePanelTester(t, store, panel, 900, 700)
	tt.Frame()
	tt.Frame()

	if rawFetches != 0 {
		t.Fatalf("expected 0 /api/v1/files/raw text fetches for .exe binary, got %d", rawFetches)
	}
	if tt.HasText("QueryClient") {
		t.Fatalf("stale code content bled into .exe tab; texts=%v", tt.Texts())
	}
	if !tt.HasText("Windows 可执行文件 (.exe)") || !tt.HasText("二进制文件，无法以文本预览") || !tt.HasText("打开所在文件夹") {
		t.Fatalf("expected clean binary info card for Astrorder.exe; texts=%v", tt.Texts())
	}
}

func TestSidecarOfficePreviewModeSwitchingAndLifecycle(t *testing.T) {
	labelCases := map[string]string{
		"/ws/plan.xlsx":  "Excel 打开",
		"/ws/legacy.xls": "Excel 打开",
		"/ws/spec.docx":  "Word 打开",
		"/ws/spec.doc":   "Word 打开",
		"/ws/deck.pptx":  "PPT 打开",
		"/ws/deck.ppt":   "PPT 打开",
		"/ws/report.pdf": "PDF 打开",
		"/ws/notes.txt":  "默认应用打开",
	}
	for fp, want := range labelCases {
		if got := officeAppOpenLabel(fp); got != want {
			t.Errorf("officeAppOpenLabel(%q) = %q, want %q", fp, got, want)
		}
	}

	store := newSeededStore()
	panel := New(store, nil)
	oh := bridge.NewOfficePreviewHost()
	panel.SetOfficePreviewHost(oh)
	defer func() {
		panel.Release()
		oh.Close()
	}()

	// Headless / non-Windows safely falls back to native sheet for .xlsx and webview for .docx.
	if got := panel.effectiveOfficeMode("/ws/plan.xlsx"); got != officeModeSheet {
		t.Fatalf("expected headless .xlsx mode=%q, got %q", officeModeSheet, got)
	}
	if got := panel.effectiveOfficeMode("/ws/spec.docx"); got != officeModeWebView {
		t.Fatalf("expected headless .docx mode=%q, got %q", officeModeWebView, got)
	}

	// Switching mode to webview and back to sheet works and clears active handles safely.
	panel.setOfficeMode("/ws/plan.xlsx", officeModeWebView)
	if got := panel.effectiveOfficeMode("/ws/plan.xlsx"); got != officeModeWebView {
		t.Fatalf("expected switched .xlsx mode=%q, got %q", officeModeWebView, got)
	}
	panel.setOfficeMode("/ws/plan.xlsx", officeModeSheet)
	if got := panel.effectiveOfficeMode("/ws/plan.xlsx"); got != officeModeSheet {
		t.Fatalf("expected restored .xlsx mode=%q, got %q", officeModeSheet, got)
	}

	// Requesting office embed mode on a platform without COM preview handlers gracefully degrades.
	panel.setOfficeMode("/ws/plan.xlsx", officeModeEmbed)
	if got := panel.effectiveOfficeMode("/ws/plan.xlsx"); got != officeModeSheet {
		t.Fatalf("expected unsupported office embed on non-Windows to fall back to %q, got %q", officeModeSheet, got)
	}
	panel.ClearPreviewActive()
	panel.ReleasePreview()
}
