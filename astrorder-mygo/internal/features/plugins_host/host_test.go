package plugins_host

import (
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestIsHeavyWebFileClassification(t *testing.T) {
	positives := []struct {
		path string
		want string
	}{
		{"slides/q4-review.pptx", KindPPTX},
		{"C:\\Docs\\Report.DOCX", KindDOCX},
		{"/data/budget.xlsx", KindXLSX},
		{"/docs/spec.pdf", KindPDF},
		{"diagrams/arch.drawio", KindDrawIO},
		{"diagrams/arch.drawio.xml", KindDrawIO},
		{"diagrams/arch.drawio.svg", KindDrawIO},
		{"diagrams/arch.drawio.png", KindDrawIO},
		{"diagrams/flow.dio", KindDrawIO},
		{"boards/sketch.excalidraw", KindExcalidraw},
		{"boards/sketch.excalidraw.json", KindExcalidraw},
		{"boards/sketch.excalidraw.svg", KindExcalidraw},
		{"assets/chassis.glb", KindThree},
		{"assets/chassis.gltf", KindThree},
		{"assets/part.obj", KindThree},
		{"assets/bracket.STL", KindThree},
		{"recordings/demo.mp4", KindVideo},
		{"recordings/demo.webm", KindVideo},
		{"recordings/demo.mov", KindVideo},
		{"preview/index.html?v=2#top", KindHTML},
	}

	for _, tc := range positives {
		got, ok := IsHeavyWebFile(tc.path)
		if !ok || got != tc.want {
			t.Errorf("IsHeavyWebFile(%q) = (%q, %v), want (%q, true)", tc.path, got, ok, tc.want)
		}
	}

	negatives := []string{
		"",
		"main.go",
		"App.tsx",
		"README.md",
		"diagram.svg",
		"photo.png",
		"config.json",
		"manifest.xml",
		"/workspace/src/",
	}
	for _, p := range negatives {
		if got, ok := IsHeavyWebFile(p); ok {
			t.Errorf("IsHeavyWebFile(%q) = (%q, true), want (\"\", false)", p, got)
		}
	}
}

func TestOfficialHeavyViewersCatalog(t *testing.T) {
	viewers := OfficialHeavyViewers()
	if len(viewers) != 3 {
		t.Fatalf("expected 3 official heavy viewers, got %d", len(viewers))
	}
	wantIDs := map[string]string{
		"drawio-viewer":     KindDrawIO,
		"excalidraw-viewer": KindExcalidraw,
		"three-viewer":      KindThree,
	}
	for _, v := range viewers {
		wantKind, ok := wantIDs[v.PluginID]
		if !ok {
			t.Fatalf("unexpected official viewer plugin ID %q", v.PluginID)
		}
		if v.Kind != wantKind {
			t.Errorf("viewer %q kind = %q, want %q", v.PluginID, v.Kind, wantKind)
		}
		if v.Title == "" || v.Subtitle == "" || !strings.HasPrefix(v.TargetURL, "/ext-page/") {
			t.Errorf("viewer %q missing fields: %+v", v.PluginID, v)
		}
		delete(wantIDs, v.PluginID)
	}
	if len(wantIDs) != 0 {
		t.Fatalf("missing official heavy viewers: %v", wantIDs)
	}

	// Verify defensive copy.
	viewers[0].Title = "mutated"
	fresh := OfficialHeavyViewers()
	if fresh[0].Title == "mutated" {
		t.Fatalf("OfficialHeavyViewers did not return a defensive copy")
	}
}

func TestResolveTargetURLAuthAndOriginSafety(t *testing.T) {
	client := api.NewClientWithHTTP("http://127.0.0.1:30001", "secret-browser-token", nil)
	host := New(bridge.NewWebHost(), client, state.NewStore())

	// 1. Relative /ext-page path resolves against backend and attaches token.
	extSpec := ViewerSpecForPluginPage("drawio-viewer", "drawio-viewer", "流程图", "")
	extURL := host.ResolveTargetURL(extSpec)
	parsed, err := url.Parse(extURL)
	if err != nil {
		t.Fatalf("parse resolved ext URL: %v", err)
	}
	if parsed.Scheme != "http" || parsed.Host != "127.0.0.1:30001" || parsed.Path != "/ext-page/drawio-viewer/drawio-viewer" {
		t.Fatalf("unexpected resolved ext URL: %q", extURL)
	}
	if parsed.Query().Get("token") != "secret-browser-token" {
		t.Fatalf("expected backend token attached, got %q", extURL)
	}

	// 2. Relative /sidecar-preview path resolves via ViewerSpecForFile and attaches token.
	fileSpec, ok := ViewerSpecForFile("docs/deck.pptx", "/ws/docs/deck.pptx", "sess-1", "local")
	if !ok {
		t.Fatalf("expected ViewerSpecForFile to match .pptx")
	}
	fileURL := host.ResolveTargetURL(fileSpec)
	if !strings.HasPrefix(fileURL, "http://127.0.0.1:30001/sidecar-preview?") || !strings.Contains(fileURL, "token=secret-browser-token") {
		t.Fatalf("unexpected sidecar preview URL: %q", fileURL)
	}

	// 3. Existing ticket query param must NOT be duplicated with token.
	ticketSpec := ViewerSpec{TargetURL: "/ext-page/acme/board?ticket=one-shot-ticket"}
	ticketURL := host.ResolveTargetURL(ticketSpec)
	if strings.Contains(ticketURL, "secret-browser-token") || !strings.Contains(ticketURL, "ticket=one-shot-ticket") {
		t.Fatalf("expected existing ticket preserved without appending token, got %q", ticketURL)
	}

	// 4. Third-party external URL must NEVER receive Astrorder's auth token.
	thirdParty := ViewerSpec{TargetURL: "https://example.com/embed/viewer"}
	extThirdURL := host.ResolveTargetURL(thirdParty)
	if extThirdURL != "https://example.com/embed/viewer" {
		t.Fatalf("third-party URL must not receive backend token, got %q", extThirdURL)
	}

	// 5. DBX proxy URL (/api/v1/plugins/dbx/) preserves trailing slash and attaches backend token safely.
	dbxSpec := ViewerSpec{
		Kind:      KindDBX,
		PluginID:  "dbx-viewer",
		Title:     "DBX 数据库工作台",
		Subtitle:  "/api/v1/plugins/dbx/",
		TargetURL: "/api/v1/plugins/dbx/",
	}
	dbxURL := host.ResolveTargetURL(dbxSpec)
	dbxParsed, err := url.Parse(dbxURL)
	if err != nil {
		t.Fatalf("parse resolved DBX URL: %v", err)
	}
	if dbxParsed.Scheme != "http" || dbxParsed.Host != "127.0.0.1:30001" || dbxParsed.Path != "/api/v1/plugins/dbx/" {
		t.Fatalf("unexpected resolved DBX URL: %q", dbxURL)
	}
	if dbxParsed.Query().Get("token") != "secret-browser-token" {
		t.Fatalf("expected backend token attached to DBX proxy URL, got %q", dbxURL)
	}
	if KindDisplayLabel(KindDBX) != "DBX 数据库工作台" || KindIconName(KindDBX) != "database" {
		t.Fatalf("unexpected KindDBX metadata: label=%q icon=%q", KindDisplayLabel(KindDBX), KindIconName(KindDBX))
	}

	// 6. Relative same-origin (WASM) client resolves /api/v1/plugins/dbx/ cleanly.
	wasmClient := api.NewClientWithHTTP("", "wasm-tok", nil)
	wasmHost := New(bridge.NewWebHost(), wasmClient, state.NewStore())
	wasmDBXURL := wasmHost.ResolveTargetURL(dbxSpec)
	if wasmDBXURL != "/api/v1/plugins/dbx/?token=wasm-tok" {
		t.Fatalf("unexpected WASM same-origin DBX URL: %q", wasmDBXURL)
	}
}

func TestHostViewToolbarFallbackReleaseAndThemes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dark  bool
		width int
	}{
		{name: "desktop_light", dark: false, width: 1100},
		{name: "desktop_dark", dark: true, width: 1100},
		{name: "compact_sidecar_dark", dark: true, width: 420},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui.TakeTurn(t)
			store := state.NewStore()
			store.SetDark(tc.dark)
			client := api.NewClientWithHTTP("http://127.0.0.1:30001", "tok-live-777", nil)
			web := bridge.NewWebHost()
			host := New(web, client, store)

			var openedURL string
			var openedPath string
			closed := false

			host.openExternalFn = func(u string, _ *ui.Context) error {
				openedURL = u
				return nil
			}
			host.openPathFn = func(p string) error {
				openedPath = p
				return nil
			}

			spec := ViewerSpec{
				Kind:      KindThree,
				Title:     "chassis.glb",
				Subtitle:  "3D 模型 / CAD 预览",
				TargetURL: "/ext-page/three-viewer/three-viewer",
				LocalPath: "/workspace/assets/chassis.glb",
				PluginID:  "three-viewer",
				PageID:    "three-viewer",
			}
			specSig := ui.NewSignal(spec)

			tt := ui.NewTester(func() {
				c := ui.Current()
				store.BindUIContext(c)
				theme.BindWindowTheme(c, store.DarkSig())
				ui.Dynamic(func() {
					host.View(specSig.Get(), func() {
						closed = true
					})
				})
			}, float32(tc.width), 720)
			t.Cleanup(tt.Close)
			tt.Frame()

			if snapDir := os.Getenv("PLUGINS_HOST_SNAPSHOT_DIR"); snapDir != "" {
				if err := os.MkdirAll(snapDir, 0o755); err == nil {
					if f, err := os.Create(filepath.Join(snapDir, tc.name+".png")); err == nil {
						_ = png.Encode(f, tt.Image())
						_ = f.Close()
					}
				}
			}

			// Verify compact 34px toolbar height at narrow sidecar widths vs 48px on desktop.
			if r, ok := tt.Find("刷新"); !ok {
				t.Fatalf("expected 刷新 button in toolbar")
			} else if tc.width < 760 {
				if r.H > 24.5 || r.Y+r.H > compactToolbarHeight+0.5 {
					t.Fatalf("compact toolbar button exceeded 34px compact bar: rect=%+v", r)
				}
			} else {
				if r.H < 27.5 || r.Y+r.H > toolbarHeight+0.5 {
					t.Fatalf("desktop toolbar button unexpected height/bounds: rect=%+v", r)
				}
			}

			// Mode pill must indicate fallback external-open mode in headless tests.
			if !tt.HasText("外部打开") {
				t.Fatalf("expected '外部打开' mode pill in toolbar; texts=%v", tt.Texts())
			}

			// Fallback card buttons & title must be rendered, and raw token must never leak.
			if !tt.HasText("chassis.glb") || !tt.HasText("在浏览器中打开") || !tt.HasText("用系统默认应用打开") {
				t.Fatalf("expected fallback card title & action buttons; texts=%v", tt.Texts())
			}
			for _, txt := range tt.Texts() {
				if strings.Contains(txt, "tok-live-777") {
					t.Fatalf("raw auth token leaked in rendered UI text: %q", txt)
				}
			}

			// Click 刷新 (works at both desktop and compact icon-only widths via .Label).
			if err := tt.Click("刷新"); err != nil {
				t.Fatalf("click 刷新: %v", err)
			}
			host.mu.Lock()
			reloads := host.reloadCount
			host.mu.Unlock()
			if reloads != 1 {
				t.Fatalf("expected reloadCount == 1 after clicking 刷新, got %d", reloads)
			}

			// Click 浏览器打开 -> authenticated backend URL.
			if err := tt.Click("浏览器打开"); err != nil {
				t.Fatalf("click 浏览器打开: %v", err)
			}
			if !strings.HasPrefix(openedURL, "http://127.0.0.1:30001/ext-page/three-viewer/three-viewer") ||
				!strings.Contains(openedURL, "token=tok-live-777") {
				t.Fatalf("unexpected OpenExternal URL: %q", openedURL)
			}

			// Click 默认应用打开 -> LocalPath.
			if err := tt.Click("默认应用打开"); err != nil {
				t.Fatalf("click 默认应用打开: %v", err)
			}
			if openedPath != spec.LocalPath {
				t.Fatalf("expected OpenPath(%q), got %q", spec.LocalPath, openedPath)
			}

			// Also verify fallback card's direct buttons wire through the same callbacks.
			openedURL = ""
			openedPath = ""
			if err := tt.Click("在浏览器中打开"); err != nil {
				t.Fatalf("click fallback 在浏览器中打开: %v", err)
			}
			if !strings.Contains(openedURL, "three-viewer") {
				t.Fatalf("expected fallback card OpenExternal to open three-viewer URL, got %q", openedURL)
			}
			if err := tt.Click("用系统默认应用打开"); err != nil {
				t.Fatalf("click fallback 用系统默认应用打开: %v", err)
			}
			if openedPath != spec.LocalPath {
				t.Fatalf("expected fallback card OpenPath(%q), got %q", spec.LocalPath, openedPath)
			}

			// Click 关闭 -> calls web.Release() + onClose().
			if err := tt.Click("关闭"); err != nil {
				t.Fatalf("click 关闭: %v", err)
			}
			if !closed {
				t.Fatalf("expected onClose callback to fire when clicking 关闭")
			}
			if web.Active() || web.CurrentURL() != "" {
				t.Fatalf("expected web.Release() to leave WebHost idle")
			}

			// When LocalPath == "", toolbar must NOT render "默认应用打开".
			nextSpec := specSig.Peek()
			nextSpec.LocalPath = ""
			specSig.Set(nextSpec)
			tt.Frame()
			if err := tt.Click("默认应用打开"); err == nil {
				t.Fatalf("expected toolbar '默认应用打开' to be absent when LocalPath is empty")
			}

			if got := tt.Untracked(); len(got) != 0 {
				t.Fatalf("unexpected untracked reads: %v", got)
			}
			if got := tt.OwnedWrites(); len(got) != 0 {
				t.Fatalf("unexpected owned writes: %v", got)
			}
			if got := tt.StaticEffects(); len(got) != 0 {
				t.Fatalf("unexpected static effects: %v", got)
			}
		})
	}
}

func TestOfficialWebViewPluginPagesCatalogAndEmbedThemeResolution(t *testing.T) {
	pages := OfficialWebViewPluginPages()
	if len(pages) != 5 {
		t.Fatalf("expected 5 official WebView plugin pages, got %d", len(pages))
	}

	wantPaths := map[string]string{
		"im-bridge":                  "/im-bridge",
		"workspace-collab-stage":     "/studio",
		"web-sentinel":               "/web-sentinel",
		"colab-compute":              "/colab-compute",
		"workspace-noosphere-avatar": "/noosphere/voice",
	}

	store := state.NewStore()
	client := api.NewClientWithHTTP("http://127.0.0.1:30001", "secret-tok", nil)
	host := New(bridge.NewWebHost(), client, store)

	for pluginID, wantPath := range wantPaths {
		spec, ok := LookupWebViewPluginPage(pluginID)
		if !ok {
			t.Fatalf("LookupWebViewPluginPage(%q) returned false", pluginID)
		}
		if spec.Kind != KindWebPlugin || spec.Title == "" || spec.PageID == "" || spec.IconName == "" {
			t.Fatalf("incomplete ViewerSpec for %q: %+v", pluginID, spec)
		}

		// Light theme resolution
		store.SetDark(false)
		lightURL := host.ResolveTargetURL(spec)
		parsed, err := url.Parse(lightURL)
		if err != nil {
			t.Fatalf("parse light URL for %q: %v", pluginID, err)
		}
		if parsed.Path != wantPath {
			t.Fatalf("%q light path = %q, want %q", pluginID, parsed.Path, wantPath)
		}
		if parsed.Query().Get("embed") != "1" || parsed.Query().Get("theme") != "light" || parsed.Query().Get("token") != "secret-tok" {
			t.Fatalf("%q unexpected light query: %q", pluginID, lightURL)
		}

		// Dark theme resolution
		store.SetDark(true)
		darkURL := host.ResolveTargetURL(spec)
		parsedDark, err := url.Parse(darkURL)
		if err != nil {
			t.Fatalf("parse dark URL for %q: %v", pluginID, err)
		}
		if parsedDark.Query().Get("embed") != "1" || parsedDark.Query().Get("theme") != "dark" || parsedDark.Query().Get("token") != "secret-tok" {
			t.Fatalf("%q unexpected dark query: %q", pluginID, darkURL)
		}
	}

	// Route-to-WebView lookup maps the 4 standalone NavRail routes and NEVER intercepts native routes.
	routeCases := []struct {
		route  state.Route
		subTab string
		wantID string
	}{
		{state.RouteCollab, state.CollabTabIMBridge, "im-bridge"},
		{state.RouteCollab, state.CollabTabStage, "workspace-collab-stage"},
		{state.RouteOps, state.OpsTabWebSentinel, "web-sentinel"},
		{state.RouteOps, state.OpsTabColab, "colab-compute"},
	}
	for _, tc := range routeCases {
		spec, ok := LookupWebViewPluginByRoute(tc.route, tc.subTab)
		if !ok || spec.PluginID != tc.wantID {
			t.Fatalf("LookupWebViewPluginByRoute(%q, %q) = (%q, %v), want (%q, true)", tc.route, tc.subTab, spec.PluginID, ok, tc.wantID)
		}
	}

	nativeKeep := []struct {
		route  state.Route
		subTab string
	}{
		{state.RouteNoosphere, state.NoosphereTabPulse},
		{state.RouteNoosphere, state.NoosphereTabFlow},
		{state.RouteNoosphere, state.NoosphereTabSelf},
		{state.RouteNoosphere, state.NoosphereTabCouncil},
		{state.RouteNoosphere, state.NoosphereTabConstellation},
		{state.RouteNoosphere, state.NoosphereTabCodex},
		{state.RouteMeetings, ""},
		{state.RouteOps, state.OpsTabMonitor},
		{state.RouteOps, state.OpsTabAccounts},
		{state.RouteOps, state.OpsTabAnalytics},
		{state.RouteCollab, state.CollabTabBots},
		{state.RouteCollab, state.CollabTabGroups},
	}
	for _, tc := range nativeKeep {
		if spec, ok := LookupWebViewPluginByRoute(tc.route, tc.subTab); ok {
			t.Fatalf("native route (%q, %q) must NOT redirect to WebView, got %+v", tc.route, tc.subTab, spec)
		}
	}

	// stripEmbedQuery removes embed=1 for external browser open while keeping theme & token.
	stripped := stripEmbedQuery("http://127.0.0.1:30001/studio?embed=1&theme=dark&token=abc")
	sp, err := url.Parse(stripped)
	if err != nil {
		t.Fatalf("parse stripped URL: %v", err)
	}
	if sp.Path != "/studio" || sp.Query().Has("embed") || sp.Query().Get("theme") != "dark" || sp.Query().Get("token") != "abc" {
		t.Fatalf("unexpected stripped external URL: %q", stripped)
	}
}

func TestViewerSpecForFileResolvesFullPathAndEmbedMode(t *testing.T) {
	cases := []struct {
		rel      string
		full     string
		wantKind string
		wantPath string
	}{
		{"docs/report.html", "/ws/docs/report.html", KindHTML, "/api/v1/files/raw"},
		{"data/budget.xlsx", "/ws/data/budget.xlsx", KindXLSX, "/sidecar-preview"},
		{"media/clip.mkv", "/ws/media/clip.mkv", KindVideo, "/sidecar-preview"},
		{"media/memo.mp3", "/ws/media/memo.mp3", KindAudio, "/sidecar-preview"},
		{"arch/system.drawio", "/ws/arch/system.drawio", KindDrawIO, "/sidecar-preview"},
	}
	for _, tc := range cases {
		spec, ok := ViewerSpecForFile(tc.rel, tc.full, "sess-1", "wsl")
		if !ok {
			t.Fatalf("expected %s to be recognized as heavy web file", tc.rel)
		}
		if spec.Kind != tc.wantKind {
			t.Fatalf("ViewerSpecForFile(%s).Kind = %q, want %q", tc.rel, spec.Kind, tc.wantKind)
		}
		u, err := url.Parse(spec.TargetURL)
		if err != nil {
			t.Fatalf("parse TargetURL %q: %v", spec.TargetURL, err)
		}
		if u.Path != tc.wantPath {
			t.Fatalf("TargetURL path for %s = %q, want %q", tc.rel, u.Path, tc.wantPath)
		}
		q := u.Query()
		if q.Get("path") != tc.full || q.Get("session_id") != "sess-1" || q.Get("connection_id") != "wsl" {
			t.Fatalf("unexpected TargetURL query for %s: %q", tc.rel, spec.TargetURL)
		}
		if tc.wantPath == "/sidecar-preview" {
			if q.Get("embed") != "1" || q.Get("kind") != tc.wantKind {
				t.Fatalf("expected embed=1 & kind=%s for %s, got %q", tc.wantKind, tc.rel, spec.TargetURL)
			}
		}
	}
}

func TestViewerSpecForAttachmentVideoURL(t *testing.T) {
	spec, ok := ViewerSpecForFile(
		"/api/v1/attachments/3156bbe6?name=Fancun_Rec_20261230_125005.mp4",
		"/api/v1/attachments/3156bbe6?name=Fancun_Rec_20261230_125005.mp4",
		"sess-1", "ssh-wsl",
	)
	if !ok || spec.Kind != KindVideo {
		t.Fatalf("expected KindVideo for attachment mp4, got ok=%v kind=%q", ok, spec.Kind)
	}
	u, err := url.Parse(spec.TargetURL)
	if err != nil {
		t.Fatalf("parse TargetURL: %v", err)
	}
	q := u.Query()
	if q.Get("path") != "/api/v1/attachments/3156bbe6" || q.Get("name") != "Fancun_Rec_20261230_125005.mp4" {
		t.Fatalf("unexpected attachment preview query: %q", spec.TargetURL)
	}
}
