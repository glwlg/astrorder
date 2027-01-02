package mobile

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func makeMobileDemoPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 217, G: 83, B: 30, A: 255})
		}
	}
	var buf strings.Builder
	_ = buf
	f := &memBuf{}
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return f.b
}

type memBuf struct{ b []byte }

func (m *memBuf) Write(p []byte) (int, error) {
	m.b = append(m.b, p...)
	return len(p), nil
}

func TestMobileMarkdownLinkOpensMediaImageDocumentAndDirectory(t *testing.T) {
	ui.TakeTurn(t)
	demoPNG := makeMobileDemoPNG(t, 320, 200)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/raw":
			p := r.URL.Query().Get("path")
			switch {
			case strings.HasSuffix(p, "_poster.jpg"):
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(demoPNG)
			case strings.HasSuffix(p, "_TREATMENT.md"):
				w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
				_, _ = w.Write([]byte("# 分镜策划稿\n\n- 开场 00:00-00:05：产品总览\n- 核心亮点：脱敏零泄漏\n"))
			case strings.HasSuffix(p, "_subtitles_zh.srt"):
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = w.Write([]byte("1\n00:00:00,000 --> 00:00:04,000\n方寸安全工作台，让企业文档安全可用。\n"))
			case strings.HasSuffix(p, "fancun-safe-workspace"):
				http.Error(w, `{"detail":"File was not found"}`, http.StatusNotFound)
			default:
				http.NotFound(w, r)
			}
		case "/api/v1/files/tree":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.FileTree{
				Root: "/home/luwei/workspace/video/fancun-safe-workspace",
				Items: []api.FileTreeEntry{
					{Name: "final_v1.mp4", Path: "/home/luwei/workspace/video/fancun-safe-workspace/final_v1.mp4", IsDir: false, Size: 50 * 1024 * 1024},
					{Name: "README.md", Path: "/home/luwei/workspace/video/fancun-safe-workspace/README.md", IsDir: false, Size: 1024},
				},
			})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "ssh-antigravity-ssh-c5f7", Kind: "antigravity", Name: "WSL AGY", ConnectionID: "ssh-c5f7"},
		},
		Sessions: []api.Session{
			{
				ID:           "sess-fancun",
				AgentID:      "ssh-antigravity-ssh-c5f7",
				Title:        "Fancun",
				Workspace:    "/home/luwei/workspace/fancun",
				ConnectionID: "ssh-c5f7",
				Status:       "idle",
			},
		},
	})
	st.SetActiveSession("ssh-antigravity-ssh-c5f7", "sess-fancun")

	client := api.NewClientWithHTTP(srv.URL, "secret-tok", srv.Client())
	app := NewMobileApp(st, client, ServerConfig{ActiveURL: srv.URL, Token: "secret-tok"})
	tt := ui.NewTester(app.View, 390, 844)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify standalone Markdown preview disables ShareSelection so users can select & copy text directly.
	if app.mdPreviewOpts.ShareSelection {
		t.Fatalf("expected mdPreviewOpts.ShareSelection=false so file preview markdown is selectable")
	}

	// 1. Tapping a file:// .mp4 video link opens the on-demand WKWebView media overlay
	//    pointed at /api/v1/files/raw with session_id & connection_id (and NEVER plaintext ?token=,
	//    relying on WKWebView SetAuthCookie per P1-14!).
	app.handleMarkdownLink("file:///home/luwei/workspace/video/output/job-20261231_v1.mp4")
	tt.Frame()
	if !app.WebOverlayOpen() {
		t.Fatalf("expected MP4 file:// link to open WebOverlay media viewer")
	}
	if !strings.HasPrefix(app.WebOverlayID(), "media-video:") {
		t.Fatalf("expected media-video overlay ID, got %q", app.WebOverlayID())
	}
	gotURL := app.WebOverlayURL()
	for _, want := range []string{"/api/v1/files/raw?", "job-20261231_v1.mp4", "session_id=sess-fancun", "connection_id=ssh-c5f7"} {
		if !strings.Contains(gotURL, want) {
			t.Fatalf("video overlay URL missing %q: %q", want, gotURL)
		}
	}
	if strings.Contains(gotURL, "token=") || strings.Contains(gotURL, "secret-tok") {
		t.Fatalf("P1-14 violation: video overlay URL must NOT expose plaintext token in query: %q", gotURL)
	}
	if strings.Contains(gotURL, "embed=1") {
		t.Fatalf("raw media URL should not append embed=1: %q", gotURL)
	}
	app.CloseWebOverlay()
	tt.Frame()

	// 2. Tapping a file:// .jpg poster link opens pure native GPU Mobile Lightbox!
	app.handleMarkdownLink("file:///home/luwei/workspace/video/output/job-20261231_poster.jpg")
	tt.Frame()
	var lb state.LightboxState
	st.Read(func(s *state.State) { lb = s.Lightbox })
	if !lb.Open || len(lb.Images) != 1 || lb.Images[0].Name != "job-20261231_poster.jpg" || !strings.Contains(lb.Images[0].URL, "/api/v1/files/raw?") {
		t.Fatalf("expected native Lightbox opened for poster.jpg, got %+v", lb)
	}
	st.CloseLightbox()
	tt.Frame()

	// 3. Tapping a file:// .md link opens native Braun File Reader with rendered Markdown & 源码 toggle!
	app.handleMarkdownLink("file:///home/luwei/workspace/video/output/job-20261231_TREATMENT.md")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("分镜策划稿") && tt.HasText("脱敏零泄漏") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !app.FilePreviewOpen() || !tt.HasText("分镜策划稿") || !tt.HasText("源码") {
		t.Fatalf("expected native Markdown file preview loaded; texts=%v", tt.Texts())
	}

	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"
	if err := os.MkdirAll(snapDir, 0o755); err == nil {
		if f, err := os.Create(filepath.Join(snapDir, "audit_mobile_file_preview_md.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// Toggle 源码 -> shows raw markdown heading "# 分镜策划稿"
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("click 源码 toggle: %v", err)
	}
	tt.Frame()
	if !tt.HasText("# 分镜策划稿") {
		t.Fatalf("expected raw markdown source after clicking 源码; texts=%v", tt.Texts())
	}

	// 4. Tapping a file:// .srt subtitle link opens clean UTF-8 text preview!
	app.handleMarkdownLink("file:///home/luwei/workspace/video/output/job-20261231_subtitles_zh.srt")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("方寸安全工作台") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("方寸安全工作台") {
		t.Fatalf("expected SRT subtitle text rendered; texts=%v", tt.Texts())
	}

	// 5. Tapping a directory link ("file:///.../fancun-safe-workspace") falls back to Directory Listing
	//    and tapping final_v1.mp4 inside opens the video media viewer!
	app.handleMarkdownLink("file:///home/luwei/workspace/video/fancun-safe-workspace")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("final_v1.mp4") && tt.HasText("README.md") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("final_v1.mp4") || !tt.HasText("2 项") {
		t.Fatalf("expected directory fallback listing; texts=%v", tt.Texts())
	}
	if err := tt.Click("打开 final_v1.mp4"); err != nil {
		t.Fatalf("click final_v1.mp4 inside directory preview: %v", err)
	}
	tt.Frame()
	if !app.WebOverlayOpen() || !strings.HasPrefix(app.WebOverlayID(), "media-video:") {
		t.Fatalf("expected tapping MP4 inside directory to open video overlay, open=%v id=%q", app.WebOverlayOpen(), app.WebOverlayID())
	}
}

func TestMobileFilePreviewUTF8BoundaryLineAnchorAndSafeArea(t *testing.T) {
	ui.TakeTurn(t)

	// 1. [P2-1] UTF-8 8KB boundary test: >8KB valid Chinese text and 4-byte emoji split right at byte 8192
	// must NOT be misclassified as binary.
	for pad := 0; pad < 4; pad++ {
		prefix := strings.Repeat("a", pad)
		cjkDoc := []byte(prefix + strings.Repeat("星序中文文本测试", 1200))
		if mobLooksBinary(cjkDoc) {
			t.Fatalf("pad=%d: valid >8KB CJK UTF-8 document falsely classified as binary", pad)
		}
		emojiDoc := []byte(prefix + strings.Repeat("🚀", 3000))
		if mobLooksBinary(emojiDoc) {
			t.Fatalf("pad=%d: valid >8KB 4-byte emoji UTF-8 document falsely classified as binary", pad)
		}
	}
	// Real binary payloads (NUL bytes, PNG signature) must still be detected as binary.
	if !mobLooksBinary([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}) {
		t.Fatalf("expected PNG header with NUL bytes to be detected as binary")
	}

	// 2. [P2-1] Line anchor parsing (:L123, #L12-L15, :42:10) and file preview highlight rendering.
	p1, a1 := mobSplitFilePathAndAnchor("/workspace/app/main.go:L12")
	if p1 != "/workspace/app/main.go" || a1 != "L12" {
		t.Fatalf("mobSplitFilePathAndAnchor(:L12) = (%q, %q)", p1, a1)
	}
	s1, e1 := mobParseLineAnchor(a1)
	if s1 != 12 || e1 != 12 {
		t.Fatalf("mobParseLineAnchor(%q) = (%d, %d), want (12, 12)", a1, s1, e1)
	}
	s2, e2 := mobParseLineAnchor("L10-L15")
	if s2 != 10 || e2 != 15 {
		t.Fatalf("mobParseLineAnchor(L10-L15) = (%d, %d), want (10, 15)", s2, e2)
	}
	s3, e3 := mobParseLineAnchor("L42:8")
	if s3 != 42 || e3 != 42 {
		t.Fatalf("mobParseLineAnchor(L42:8) = (%d, %d), want (42, 42)", s3, e3)
	}

	var linesBuilder strings.Builder
	for i := 1; i <= 40; i++ {
		linesBuilder.WriteString("line content ")
		linesBuilder.WriteString(strings.Repeat("中文", 2))
		linesBuilder.WriteString(" #")
		linesBuilder.WriteString(strings.Repeat("x", 1))
		linesBuilder.WriteString("\n")
	}
	codeContent := linesBuilder.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/files/raw" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte(codeContent))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "AGY"}},
		Sessions: []api.Session{{ID: "s1", AgentID: "agy-1", Workspace: "/workspace/app", Status: "idle"}},
	})
	st.SetActiveSession("agy-1", "s1")
	client := api.NewClientWithHTTP(srv.URL, "secret-tok", srv.Client())
	app := NewMobileApp(st, client, ServerConfig{ActiveURL: srv.URL, Token: "secret-tok"})

	tt := ui.NewTester(app.View, 390, 844)
	t.Cleanup(tt.Close)
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()

	app.handleMarkdownLink("file:///workspace/app/sample.go#L12-L14")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("sample.go · L12-L14") && tt.HasText("  12") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("sample.go · L12-L14") || !tt.HasText("  12") {
		t.Fatalf("expected anchored line preview rendered; texts=%v", tt.Texts())
	}

	// 3. [P1-15] Verify top bar does NOT double-stack SafeTop (59pt + 59pt = 118pt):
	// the back button ("返回") must sit directly inside the first 59+44=103pt band.
	if b, ok := tt.Find("返回"); ok {
		if b.Y > 95 {
			t.Fatalf("P1-15 double SafeTop regression: back button Y=%.1f (expected <=95 with 59pt root inset)", b.Y)
		}
	}

	// 4. [P1-14] Verify ResolveSafeExternalURL strips plaintext ?token= on all URLs and rejects javascript:/data:.
	if got := app.ResolveSafeExternalURL("https://evil.example/steal?token=secret-tok&a=1"); strings.Contains(got, "token=") || strings.Contains(got, "secret-tok") {
		t.Fatalf("P1-14 leak on third-party URL: %q", got)
	}
	if got := app.ResolveSafeExternalURL("/api/v1/files/raw?path=/tmp/a.txt&token=secret-tok"); strings.Contains(got, "token=") || strings.Contains(got, "secret-tok") {
		t.Fatalf("P1-14 leak on same-origin external URL: %q", got)
	}
	if got := app.ResolveSafeExternalURL("javascript:alert(1)"); got != "" {
		t.Fatalf("P1-14 javascript: scheme must be rejected, got %q", got)
	}
	if got := app.ResolveSafeExternalURL("mailto:test@example.com"); got != "mailto:test@example.com" {
		t.Fatalf("mailto: should pass through untouched without token, got %q", got)
	}
}
