package bridge

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

func TestWebHostFallbackCardAndActionsLightAndDark(t *testing.T) {
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui.TakeTurn(t)
			host := NewWebHost()
			if host.Supported() {
				t.Fatalf("expected Supported() == false when no window is attached")
			}
			if host.Active() {
				t.Fatalf("expected Active() == false before any Ensure")
			}

			var openedURL string
			var openedPath string
			host.openExternalFn = func(u string, _ *ui.Context) error {
				openedURL = u
				return nil
			}
			host.openPathFn = func(p string) error {
				openedPath = p
				return nil
			}

			targetURL := "http://127.0.0.1:30001/ext-page/drawio-viewer/drawio-viewer?token=secret-tok-999&view=full"
			localPath := "/workspace/architecture.drawio"
			host.SetFallbackMeta("流程图与架构图编辑器", "Draw.io 重型视图回退卡片", localPath)

			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(theme.UITheme(tc.dark))
				host.Render(targetURL, BackgroundCSS(tc.dark))
			}, 900, 640)
			tt.Frame()

			if !tt.HasText("流程图与架构图编辑器") {
				t.Fatalf("expected fallback card title; texts=%v", tt.Texts())
			}
			if !tt.HasText("在浏览器中打开") {
				t.Fatalf("expected '在浏览器中打开' button in fallback card; texts=%v", tt.Texts())
			}
			if !tt.HasText("用系统默认应用打开") {
				t.Fatalf("expected '用系统默认应用打开' button in fallback card; texts=%v", tt.Texts())
			}

			// Verify raw auth token is NEVER leaked in visible UI text.
			for _, txt := range tt.Texts() {
				if strings.Contains(txt, "secret-tok-999") {
					t.Fatalf("raw auth token leaked in rendered fallback card text: %q", txt)
				}
			}

			if err := tt.Click("在浏览器中打开"); err != nil {
				t.Fatalf("click 在浏览器中打开: %v", err)
			}
			if openedURL != targetURL {
				t.Fatalf("expected OpenExternal(%q), got %q", targetURL, openedURL)
			}

			if err := tt.Click("用系统默认应用打开"); err != nil {
				t.Fatalf("click 用系统默认应用打开: %v", err)
			}
			if openedPath != localPath {
				t.Fatalf("expected OpenPath(%q), got %q", localPath, openedPath)
			}

			// Empty local path should disable "用系统默认应用打开".
			openedPath = ""
			host.SetFallbackMeta("流程图与架构图编辑器", "无本地路径", "")
			tt.Frame()
			if !tt.HasText("用系统默认应用打开") {
				t.Fatalf("expected disabled '用系统默认应用打开' button to remain present")
			}
			_ = tt.Click("用系统默认应用打开")
			if openedPath != "" {
				t.Fatalf("expected disabled OpenPath button not to fire, got %q", openedPath)
			}
			if u := tt.Untracked(); len(u) > 0 {
				t.Fatalf("unexpected untracked reads: %v", u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Fatalf("unexpected owned writes: %v", ow)
			}
			if se := tt.StaticEffects(); len(se) > 0 {
				t.Fatalf("unexpected static effects: %v", se)
			}
		})
	}
}

func TestWebHostEnsureAndReleaseLifecycle(t *testing.T) {
	// Nil receiver safety.
	var nilHost *WebHost
	if nilHost.Supported() || nilHost.Active() || nilHost.CurrentURL() != "" || nilHost.LastError() != "" {
		t.Fatalf("nil WebHost should safely report inactive zero values")
	}
	nilHost.Release()

	host := NewWebHost()
	host.SetScrollToContainer(true)
	host.SetAuthCookie("http://127.0.0.1:30001", "tok-123")

	// Without an attached window, Ensure must NOT spawn WebView2 and must return a clean error.
	err := host.Ensure("http://127.0.0.1:30001/ext-page/three-viewer/three-viewer", BackgroundCSS(false))
	if err == nil {
		t.Fatalf("expected Ensure without attached window (or in stub build) to return error")
	}
	if HybridBuild && runtime.GOOS != "js" && !errors.Is(err, ErrNoWindow) {
		t.Fatalf("expected ErrNoWindow in hybrid build without window, got %v", err)
	}
	if (!HybridBuild || runtime.GOOS == "js") && !errors.Is(err, ErrWebViewUnsupported) {
		t.Fatalf("expected ErrWebViewUnsupported in stub/headless-js build, got %v", err)
	}
	if host.Active() {
		t.Fatalf("expected Active() == false after failed Ensure")
	}
	// Reload on idle host must never panic.
	_ = host.Reload()

	// Release must clear error/url state and remain idempotent.
	host.Release()
	host.Release()
	if host.Active() || host.CurrentURL() != "" || host.LastError() != "" {
		t.Fatalf("expected Release() to reset state, got active=%v url=%q err=%q",
			host.Active(), host.CurrentURL(), host.LastError())
	}

	// Concurrent safety under -race.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			host.SetFallbackMeta("Title", "Sub", "/tmp/a.pdf")
			host.SetAuthCookie("http://127.0.0.1:30001", "tok")
			_ = host.Supported()
			_ = host.Active()
			_ = host.CurrentURL()
			_ = host.LastError()
			_ = host.Ensure("http://127.0.0.1:30001/ext-page/a/b", BackgroundCSS(idx%2 == 0))
			host.Release()
		}(i)
	}
	wg.Wait()
}

func TestRedactURLForDisplayAndBackgroundCSS(t *testing.T) {
	if got := BackgroundCSS(false); got != "#F5F4F0" {
		t.Fatalf("light BackgroundCSS = %q, want #F5F4F0", got)
	}
	if got := BackgroundCSS(true); got != "#131416" {
		t.Fatalf("dark BackgroundCSS = %q, want #131416", got)
	}
	if got := LightDarkBackgroundCSS(); got != "light-dark(#F5F4F0, #131416)" {
		t.Fatalf("LightDarkBackgroundCSS = %q", got)
	}

	redacted := RedactURLForDisplay("http://127.0.0.1:30001/sidecar-preview?path=deck.pptx&token=abc123&ticket=xyz")
	if strings.Contains(redacted, "abc123") || strings.Contains(redacted, "xyz") {
		t.Fatalf("expected token and ticket to be redacted, got %q", redacted)
	}
	if !strings.Contains(redacted, "path=deck.pptx") {
		t.Fatalf("expected non-sensitive params to remain intact, got %q", redacted)
	}

	plain := "https://example.com/viewer?page=2"
	if got := RedactURLForDisplay(plain); got != plain {
		t.Fatalf("expected clean URL unchanged, got %q", got)
	}

	dbxRedacted := RedactURLForDisplay("http://127.0.0.1:30188/api/v1/plugins/dbx/?token=secret-dbx-999")
	if strings.Contains(dbxRedacted, "secret-dbx-999") {
		t.Fatalf("expected DBX token to be redacted, got %q", dbxRedacted)
	}
	if !strings.Contains(dbxRedacted, "/api/v1/plugins/dbx/") {
		t.Fatalf("expected DBX proxy trailing slash path preserved, got %q", dbxRedacted)
	}
}

func TestDefaultOpenExternalHeadlessFallback(t *testing.T) {
	ui.TakeTurn(t)
	host := NewWebHost()
	target := "http://127.0.0.1:30001/ext-page/excalidraw-viewer/excalidraw-viewer"
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		host.Render(target, BackgroundCSS(false))
	}, 800, 520)
	tt.Frame()

	if err := tt.Click("在浏览器中打开"); err != nil {
		t.Fatalf("click 在浏览器中打开: %v", err)
	}
	urls := tt.OpenedURLs()
	if len(urls) != 1 || urls[0] != target {
		t.Fatalf("expected headless c.OpenURL(%q), got %v", target, urls)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
}

func TestWebHostCloseAndOpenNoosphereCallbacks(t *testing.T) {
	var nilHost *WebHost
	nilHost.SetOnCloseRequest(func() {})
	nilHost.SetOnOpenNoosphere(func(string) {})
	nilHost.TriggerCloseRequest()

	host := NewWebHost()
	var closeHits atomic.Int32
	var openedPaths []string
	host.SetOnCloseRequest(func() {
		closeHits.Add(1)
	})
	host.SetOnOpenNoosphere(func(p string) {
		openedPaths = append(openedPaths, p)
	})

	host.TriggerCloseRequest()
	host.TriggerCloseRequest()
	if got := closeHits.Load(); got != 2 {
		t.Fatalf("expected TriggerCloseRequest to invoke close callback twice, got %d", got)
	}

	// Concurrent TriggerCloseRequest / SetOnCloseRequest safety under -race.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			host.TriggerCloseRequest()
			host.SetOnOpenNoosphere(func(string) {})
		}()
	}
	wg.Wait()
	_ = openedPaths
}

func TestWebHostReactiveThemeAndFallbackMetaUpdates(t *testing.T) {
	ui.TakeTurn(t)
	host := NewWebHost()
	host.SetFallbackMeta("初始标题", "初始说明", "/tmp/demo.xlsx")
	show := ui.NewSignal(true)

	var ctx *ui.Context
	tt := ui.NewTester(func() {
		c := ui.Current()
		ctx = c
		c.SetTheme(theme.UITheme(false))
		ui.Show(show, func() {
			host.Render("http://127.0.0.1:30001/ext-page/a/b", "")
		})
	}, 900, 640)
	tt.Frame()
	if !tt.HasText("初始标题") || !tt.HasText("初始说明") {
		t.Fatalf("expected initial fallback metadata; texts=%v", tt.Texts())
	}

	// Cross-goroutine SetFallbackMeta must post safely via c.Post and update on next frame.
	done := make(chan struct{})
	go func() {
		host.SetFallbackMeta("更新后标题", "动态刷新说明", "")
		close(done)
	}()
	<-done
	tt.Frame()
	if !tt.HasText("更新后标题") || !tt.HasText("动态刷新说明") {
		t.Fatalf("expected updated fallback metadata after cross-goroutine SetFallbackMeta; texts=%v", tt.Texts())
	}

	// Switching theme on the UI thread must re-render cleanly via c.Theme() tracking.
	ctx.Post(func() {
		ctx.SetTheme(theme.UITheme(true))
	})
	tt.Frame()
	if !tt.HasText("更新后标题") {
		t.Fatalf("expected fallback card intact after theme switch; texts=%v", tt.Texts())
	}

	// Unmounting must clean up UI subscription via ui.OnCleanup cleanly.
	ctx.Post(func() {
		show.Set(false)
	})
	tt.Frame()
	host.SetFallbackMeta("卸载后标题", "不再订阅", "")
	tt.Frame()

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestOfficePreviewHostRenderAndSubscribeUI(t *testing.T) {
	ui.TakeTurn(t)
	host := NewOfficePreviewHost()
	notified := 0
	var unsub func()

	tt := ui.NewTester(func() {
		c := ui.Current()
		unsub = host.SubscribeUI(c, func() {
			notified++
		})
		ui.OnCleanup(unsub)
		_ = host.Render(OfficePreviewRequest{FilePath: "/tmp/plan.xlsx"})
	}, 640, 480)
	tt.Frame()

	// Cross-goroutine notifyUI must deliver safely via c.Post on next frame.
	done := make(chan struct{})
	go func() {
		host.notifyUI()
		close(done)
	}()
	<-done
	tt.Frame()
	if notified != 1 {
		t.Fatalf("expected 1 UI notification after notifyUI, got %d", notified)
	}

	unsub()
	host.notifyUI()
	tt.Frame()
	if notified != 1 {
		t.Fatalf("expected no notifications after unsubscribe, got %d", notified)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
}

func TestResolveIframeSecurityPolicyAndPostMessageOrigin(t *testing.T) {
	pageOrigin := "https://ao.example.com"

	// 1. Virtual srcdoc inline preview: strict opaque sandbox (NO allow-same-origin) and zero permissions.
	srcDocURL := RegisterSrcDocHTML("<html><body><h1>Hi</h1></body></html>")
	if !IsSrcDocURL(srcDocURL) {
		t.Fatalf("expected IsSrcDocURL(%q) == true", srcDocURL)
	}
	// Must still resolve even when plugins_host appends ?token=...
	withQuery := srcDocURL + "?token=secret-123"
	gotDoc, ok := LookupSrcDocHTML(withQuery)
	if !ok || !strings.Contains(gotDoc, "<h1>Hi</h1>") {
		t.Fatalf("LookupSrcDocHTML(%q) failed: ok=%v doc=%q", withQuery, ok, gotDoc)
	}
	srcPol := ResolveIframeSecurityPolicy(withQuery, pageOrigin)
	if !srcPol.IsSrcDoc || srcPol.SameOrigin {
		t.Fatalf("unexpected srcdoc policy flags: %+v", srcPol)
	}
	if srcPol.Sandbox != "allow-scripts" || strings.Contains(srcPol.Sandbox, "allow-same-origin") {
		t.Fatalf("srcdoc iframe must use strict sandbox without allow-same-origin, got %q", srcPol.Sandbox)
	}
	if srcPol.Allow != "" {
		t.Fatalf("srcdoc iframe must not inherit clipboard/microphone permissions, got %q", srcPol.Allow)
	}

	// 2. Trusted same-origin SPA embed route.
	spaPol := ResolveIframeSecurityPolicy("/im-bridge?embed=1&theme=dark", pageOrigin)
	if !spaPol.SameOrigin || spaPol.IsSrcDoc || spaPol.Sandbox != "" {
		t.Fatalf("expected trusted same-origin SPA policy without sandbox, got %+v", spaPol)
	}
	if !strings.Contains(spaPol.Allow, "microphone") || !strings.Contains(spaPol.Allow, "clipboard-write") {
		t.Fatalf("expected same-origin SPA allow permissions, got %q", spaPol.Allow)
	}

	// 3. Same-origin /api/v1/files/raw must NEVER inherit microphone or clipboard.
	rawPol := ResolveIframeSecurityPolicy("/api/v1/files/raw?path=demo.html", pageOrigin)
	if strings.Contains(rawPol.Allow, "microphone") || strings.Contains(rawPol.Allow, "clipboard") {
		t.Fatalf("raw workspace file must not inherit microphone/clipboard, got %+v", rawPol)
	}
	if !strings.Contains(rawPol.Sandbox, "allow-scripts") || strings.Contains(rawPol.Sandbox, "allow-same-origin") {
		t.Fatalf("raw workspace file sandbox should isolate origin, got %+v", rawPol)
	}

	// 4. Third-party external URL (/viewer?url=https://evil.example): strict sandbox & no mic/clipboard.
	extPol := ResolveIframeSecurityPolicy("https://thirdparty.example.org/app", pageOrigin)
	if extPol.SameOrigin || extPol.IsSrcDoc {
		t.Fatalf("expected cross-origin external policy, got %+v", extPol)
	}
	if extPol.Sandbox == "" || strings.Contains(extPol.Allow, "microphone") || strings.Contains(extPol.Allow, "clipboard") {
		t.Fatalf("external iframe policy too permissive: %+v", extPol)
	}

	// 5. Strict postMessage origin matching.
	if !IsTrustedPostMessageOrigin("https://ao.example.com", "https://ao.example.com:443") {
		t.Fatalf("expected default HTTPS port 443 to match same origin")
	}
	if !IsTrustedPostMessageOrigin("HTTP://192.168.1.10:30001", "http://192.168.1.10:30001") {
		t.Fatalf("expected case-insensitive LAN origin match")
	}
	for _, bad := range []string{"", "null", "http://ao.example.com", "https://evil.example.com", "https://ao.example.com:8443"} {
		if IsTrustedPostMessageOrigin(bad, pageOrigin) {
			t.Fatalf("expected untrusted origin %q to be rejected for %q", bad, pageOrigin)
		}
	}
}

func TestSrcDocRegistryBoundedAndInlinePreviewDocuments(t *testing.T) {
	// Ring eviction must keep the registry bounded even after >maxSrcDocEntries registrations.
	var firstURL string
	for i := 0; i < maxSrcDocEntries+8; i++ {
		u := RegisterSrcDocHTML("<html><body>doc-" + string(rune('A'+(i%26))) + "-" + strings.Repeat("x", i+1) + "</body></html>")
		if i == 0 {
			firstURL = u
		}
	}
	if _, ok := LookupSrcDocHTML(firstURL); ok {
		t.Fatalf("expected oldest srcdoc entry %q to be evicted past bound %d", firstURL, maxSrcDocEntries)
	}

	for _, tc := range []struct {
		kind     string
		title    string
		code     string
		contains string
	}{
		{"html", "Demo", "<div>hello</div>", "<div>hello</div>"},
		{"svg", "Chart<script>", "<svg><circle r='5'/></svg>", "&lt;script&gt;"},
		{"mermaid", "Flow", "graph TD\nA[Start] --> B[End]", "renderMermaidOffline"},
		{"drawio", "Arch", "<mxGraphModel><root><mxCell id='2' value='API' vertex='1'/></root></mxGraphModel>", "renderDrawIOOffline"},
		{"excalidraw", "Board", `{"elements":[{"type":"rectangle","x":0,"y":0,"width":80,"height":40}]}`, "renderExcalidrawOffline"},
	} {
		doc := BuildInlinePreviewHTMLDocument(tc.kind, tc.title, tc.code)
		if !strings.Contains(doc, tc.contains) {
			t.Fatalf("BuildInlinePreviewHTMLDocument(%q) missing %q", tc.kind, tc.contains)
		}
		if strings.Contains(doc, "<title>Chart<script>") {
			t.Fatalf("title was not HTML-escaped in %q", tc.kind)
		}
	}
}

func TestDownloadAndExternalURLHelpers(t *testing.T) {
	if got := SanitizeDownloadFilename(`..\..\etc/passwd"`); got != "passwd" {
		t.Fatalf("SanitizeDownloadFilename = %q, want passwd", got)
	}
	if got := SanitizeDownloadFilename("   "); got != "download.bin" {
		t.Fatalf("SanitizeDownloadFilename blank = %q, want download.bin", got)
	}
	if got := DetectDownloadMIME("notes.md", nil); !strings.HasPrefix(got, "text/markdown") {
		t.Fatalf("DetectDownloadMIME(.md) = %q", got)
	}
	if got := DetectDownloadMIME("diagram.svg", nil); !strings.HasPrefix(got, "image/svg+xml") {
		t.Fatalf("DetectDownloadMIME(.svg) = %q", got)
	}
	rawURL := BuildRawFileDownloadURL("http://127.0.0.1:30001/", "/repo/big.zip", "sess-1", "conn-1", "")
	if !strings.HasPrefix(rawURL, "http://127.0.0.1:30001/api/v1/files/raw?") ||
		!strings.Contains(rawURL, "download=1") ||
		!strings.Contains(rawURL, "session_id=sess-1") ||
		!strings.Contains(rawURL, "connection_id=conn-1") {
		t.Fatalf("unexpected BuildRawFileDownloadURL = %q", rawURL)
	}

	if _, err := ValidateExternalURL("https://example.com/a"); err != nil {
		t.Fatalf("expected https URL valid, got %v", err)
	}
	if _, err := ValidateExternalURL("/sidecar-preview?path=a.pdf"); err != nil {
		t.Fatalf("expected relative path valid, got %v", err)
	}
	for _, bad := range []string{"", "javascript:alert(1)", "//evil.example/x", "data:text/html,hi"} {
		if _, err := ValidateExternalURL(bad); err == nil {
			t.Fatalf("expected invalid external URL %q to be rejected", bad)
		}
	}
}

func TestWebHostOverlayOcclusionAndBidirectionalCallbacks(t *testing.T) {
	var nilHost *WebHost
	nilHost.SetOverlayOccluded(true)
	if nilHost.OverlayOccluded() {
		t.Fatalf("nil WebHost should report OverlayOccluded() == false")
	}
	nilHost.SetOnNavigate(func(string) {})
	nilHost.SetOnOpenSettings(func(string, string) {})
	nilHost.SetOnEscape(func() {})

	host := NewWebHost()
	host.SetOverlayOccluded(true)
	if !host.OverlayOccluded() {
		t.Fatalf("expected OverlayOccluded() == true")
	}
	host.SetOverlayOccluded(false)
	if host.OverlayOccluded() {
		t.Fatalf("expected OverlayOccluded() == false")
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			host.SetOverlayOccluded(idx%2 == 0)
			_ = host.OverlayOccluded()
			host.SetOnNavigate(func(string) {})
			host.SetOnOpenSettings(func(string, string) {})
			host.SetOnEscape(func() {})
		}(i)
	}
	wg.Wait()
}
