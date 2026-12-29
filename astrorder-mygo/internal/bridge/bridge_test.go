package bridge

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

func TestWebHostFallbackCardAndActionsLightAndDark(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := NewWebHost()
			if host.Supported() {
				t.Fatalf("expected Supported() == false when no window is attached")
			}
			if host.Active() {
				t.Fatalf("expected Active() == false before any Ensure")
			}

			var openedURL string
			var openedPath string
			host.openExternalFn = func(u string, _ ui.Services) error {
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

			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(theme.UITheme(tc.dark))
				host.Render(c, targetURL, BackgroundCSS(tc.dark))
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
	host := NewWebHost()
	target := "http://127.0.0.1:30001/ext-page/excalidraw-viewer/excalidraw-viewer"
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		host.Render(c, target, BackgroundCSS(false))
	}, 800, 520)
	tt.Frame()

	if err := tt.Click("在浏览器中打开"); err != nil {
		t.Fatalf("click 在浏览器中打开: %v", err)
	}
	urls := tt.OpenedURLs()
	if len(urls) != 1 || urls[0] != target {
		t.Fatalf("expected headless svc.OpenURL(%q), got %v", target, urls)
	}
}

func TestWebHostCloseAndOpenNoosphereCallbacks(t *testing.T) {
	var nilHost *WebHost
	nilHost.SetOnCloseRequest(func() {})
	nilHost.SetOnOpenNoosphere(func(string) {})
	nilHost.TriggerCloseRequest()

	host := NewWebHost()
	closeHits := 0
	var openedPaths []string
	host.SetOnCloseRequest(func() {
		closeHits++
	})
	host.SetOnOpenNoosphere(func(p string) {
		openedPaths = append(openedPaths, p)
	})

	host.TriggerCloseRequest()
	host.TriggerCloseRequest()
	if closeHits != 2 {
		t.Fatalf("expected TriggerCloseRequest to invoke close callback twice, got %d", closeHits)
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
