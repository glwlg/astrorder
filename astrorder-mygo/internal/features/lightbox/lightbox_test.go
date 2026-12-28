package lightbox

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makeTestPNG(t *testing.T, w, h int, col color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int, col color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func waitForCondition(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		tt.Frame()
		if cond() {
			return
		}
		select {
		case <-time.After(15 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
		}
	}
}

func TestLightboxOpenAsyncDecodeZoomPanStepCopyAndClose(t *testing.T) {
	png1 := makeTestPNG(t, 320, 200, color.RGBA{R: 217, G: 83, B: 30, A: 255})
	png2 := makeTestPNG(t, 240, 360, color.RGBA{R: 43, G: 122, B: 75, A: 255})
	png3 := makeTestPNG(t, 256, 256, color.RGBA{R: 37, G: 99, B: 235, A: 255})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/attachments/img1.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png1)
		case "/api/v1/attachments/img3.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png3)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	overlay := New(store, client)

	var hookMu sync.Mutex
	var copiedPNG []byte
	var openedURL string
	overlay.copyImageFn = func(data []byte, _ ui.Services) error {
		hookMu.Lock()
		copiedPNG = append([]byte(nil), data...)
		hookMu.Unlock()
		return nil
	}
	overlay.openExternalFn = func(u string, _ ui.Services) error {
		hookMu.Lock()
		openedURL = u
		hookMu.Unlock()
		return nil
	}

	tt := ui.NewTester(func(c *ui.Context) {
		var dark bool
		store.Read(func(st *state.State) { dark = st.Dark })
		c.SetTheme(theme.UITheme(dark))
		ui.Box(c).Fill().Children(func() {
			ui.Text(c, "Workbench Behind")
			overlay.View(c)
		})
	}, 1024, 720)

	// Closed state: 0px layout shift and no lightbox UI rendered.
	tt.Frame()
	if !tt.HasText("Workbench Behind") || tt.HasText("适应") {
		t.Fatalf("unexpected closed state texts=%v", tt.Texts())
	}

	// Open Lightbox with 3-image gallery (1 remote, 1 pre-cached bytes, 1 remote).
	store.OpenLightbox([]state.LightboxImage{
		{URL: "/api/v1/attachments/img1.png", Name: "diagram-1.png", Caption: "Architecture Overview"},
		{URL: "/api/v1/attachments/img2.png", Name: "cached-2.png", Caption: "Cached Screenshot", Bytes: png2},
		{URL: "/api/v1/attachments/img3.png", Name: "chart-3.png"},
	}, 0)

	// Wait for async FetchBytes + *ui.Bitmap decode for image 1.
	waitForCondition(t, tt, "image 1 async bitmap decode", func() bool {
		return tt.HasText("diagram-1.png") && tt.HasText("1 / 3") && tt.HasText("320 × 200 px")
	})

	// Verify cached *ui.Bitmap exists.
	overlay.mu.Lock()
	entry1 := overlay.cache["url:/api/v1/attachments/img1.png"]
	overlay.mu.Unlock()
	if entry1 == nil || entry1.bmp == nil || entry1.status != statusReady {
		t.Fatalf("expected decoded *ui.Bitmap in cache, got %+v", entry1)
	}

	// Zoom controls: +, -, keyboard =/-, 适应.
	if err := tt.Click("放大"); err != nil {
		t.Fatalf("click 放大: %v", err)
	}
	tt.Frame()
	if !tt.HasText("125%") {
		t.Fatalf("expected 125%% after zoom in; texts=%v", tt.Texts())
	}

	tt.Key(0, ui.KeyEqual)
	tt.Frame()
	if !tt.HasText("150%") {
		t.Fatalf("expected 150%% after KeyEqual; texts=%v", tt.Texts())
	}

	if err := tt.Click("缩小"); err != nil {
		t.Fatalf("click 缩小: %v", err)
	}
	tt.Frame()
	if !tt.HasText("125%") {
		t.Fatalf("expected 125%% after zoom out; texts=%v", tt.Texts())
	}

	// Drag pan the image frame -> updates PanX / PanY without closing overlay.
	frameRect, ok := tt.Find("diagram-1.png")
	if !ok {
		t.Fatal("could not find image frame for drag pan")
	}
	cx := frameRect.X + frameRect.W/2
	cy := frameRect.Y + frameRect.H/2
	tt.Press(cx, cy)
	tt.Move(cx+45, cy-30)
	tt.Release(cx+45, cy-30)
	tt.Frame()

	var panX, panY float32
	var openAfterDrag bool
	store.Read(func(st *state.State) {
		panX, panY = st.Lightbox.PanX, st.Lightbox.PanY
		openAfterDrag = st.Lightbox.Open
	})
	if !openAfterDrag {
		t.Fatal("dragging image should not close Lightbox")
	}
	if panX == 0 && panY == 0 {
		t.Fatalf("expected non-zero pan after dragging image, got (%v, %v)", panX, panY)
	}

	// Click "适应" -> resets Zoom=1.0 and Pan=(0,0).
	if err := tt.Click("适应"); err != nil {
		t.Fatalf("click 适应: %v", err)
	}
	tt.Frame()
	store.Read(func(st *state.State) {
		if st.Lightbox.Zoom != 1.0 || st.Lightbox.PanX != 0 || st.Lightbox.PanY != 0 {
			t.Fatalf("expected reset zoom=1 pan=(0,0), got zoom=%v pan=(%v,%v)", st.Lightbox.Zoom, st.Lightbox.PanX, st.Lightbox.PanY)
		}
	})

	// Copy PNG to clipboard & Open Original external URL.
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("click 复制: %v", err)
	}
	tt.Frame()
	hookMu.Lock()
	gotPNG := append([]byte(nil), copiedPNG...)
	hookMu.Unlock()
	if _, err := png.Decode(bytes.NewReader(gotPNG)); err != nil {
		t.Fatalf("expected valid PNG copied to clipboard, decode err: %v", err)
	}

	if err := tt.Click("打开原图"); err != nil {
		t.Fatalf("click 打开原图: %v", err)
	}
	tt.Frame()
	hookMu.Lock()
	gotURL := openedURL
	hookMu.Unlock()
	if gotURL != srv.URL+"/api/v1/attachments/img1.png" {
		t.Fatalf("openExternalFn got %q, want %q", gotURL, srv.URL+"/api/v1/attachments/img1.png")
	}

	// Step gallery with arrow button ("下一张") -> cached bytes image 2 decodes immediately.
	if err := tt.Click("下一张"); err != nil {
		t.Fatalf("click 下一张: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2 / 3") || !tt.HasText("cached-2.png") || !tt.HasText("240 × 360 px") {
		t.Fatalf("expected cached image 2 (2 / 3, 240x360); texts=%v", tt.Texts())
	}

	// Step gallery with keyboard Right arrow -> image 3 async loads.
	tt.Key(0, ui.KeyRight)
	waitForCondition(t, tt, "image 3 loaded via KeyRight", func() bool {
		return tt.HasText("3 / 3") && tt.HasText("chart-3.png") && tt.HasText("256 × 256 px")
	})

	// Keyboard Left arrow -> back to image 2.
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if !tt.HasText("2 / 3") {
		t.Fatalf("expected 2 / 3 after KeyLeft; texts=%v", tt.Texts())
	}

	// Render in both Light and Dark themes cleanly.
	for _, dark := range []bool{false, true} {
		store.SetDark(dark)
		tt.SetDark(dark)
		tt.Frame()
		if img := tt.Image(); img == nil || img.Bounds().Empty() {
			t.Fatalf("empty rendered frame for Lightbox (dark=%v)", dark)
		}
	}

	// Esc key closes Lightbox cleanly.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	var isOpen bool
	store.Read(func(st *state.State) { isOpen = st.Lightbox.Open })
	if isOpen {
		t.Fatal("expected Esc to close Lightbox")
	}

	// Re-open and verify click outside on dark backdrop closes Lightbox cleanly.
	store.OpenLightbox([]state.LightboxImage{
		{Name: "cached-2.png", Bytes: png2},
	}, 0)
	tt.Frame()
	if !tt.HasText("cached-2.png") {
		t.Fatal("expected Lightbox reopened")
	}
	// Click empty backdrop area near bottom-left corner (away from top bar & centered 240x360 image).
	tt.ClickAt(24, 690)
	tt.Frame()
	store.Read(func(st *state.State) { isOpen = st.Lightbox.Open })
	if isOpen {
		t.Fatal("expected clicking outside on backdrop to close Lightbox")
	}

	// Re-open with a JPEG image and verify Copy converts to valid PNG + zoomed 2x drag pan tracks 1:1.
	jpgBytes := makeTestJPEG(t, 160, 120, color.RGBA{R: 180, G: 90, B: 40, A: 255})
	store.OpenLightbox([]state.LightboxImage{
		{Name: "photo.jpg", Bytes: jpgBytes},
	}, 0)
	tt.Frame()
	if !tt.HasText("photo.jpg") || !tt.HasText("160 × 120 px") {
		t.Fatalf("expected photo.jpg decoded; texts=%v", tt.Texts())
	}
	// Zoom to 200% and drag 40px right -> PanX should advance ~40px (1:1 screen DIPs).
	for range 4 {
		tt.Key(0, ui.KeyEqual)
	}
	tt.Frame()
	if !tt.HasText("200%") {
		t.Fatalf("expected 200%% zoom; texts=%v", tt.Texts())
	}
	jpgRect, ok := tt.Find("photo.jpg")
	if !ok {
		t.Fatal("could not find photo.jpg frame")
	}
	jx := jpgRect.X + jpgRect.W/2
	jy := jpgRect.Y + jpgRect.H/2
	tt.Press(jx, jy)
	tt.Move(jx+40, jy)
	tt.Release(jx+40, jy)
	tt.Frame()
	store.Read(func(st *state.State) {
		if st.Lightbox.PanX < 35 || st.Lightbox.PanX > 45 {
			t.Fatalf("expected 1:1 pan near 40 DIPs at 200%% zoom, got PanX=%v", st.Lightbox.PanX)
		}
	})
	hookMu.Lock()
	copiedPNG = nil
	hookMu.Unlock()
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("click 复制 for jpeg: %v", err)
	}
	tt.Frame()
	hookMu.Lock()
	convertedPNG := append([]byte(nil), copiedPNG...)
	hookMu.Unlock()
	if _, err := png.Decode(bytes.NewReader(convertedPNG)); err != nil {
		t.Fatalf("expected JPEG to convert to valid PNG for clipboard, err: %v", err)
	}

	// Verify close button ("关闭") closes Lightbox cleanly.
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("click 关闭: %v", err)
	}
	tt.Frame()
	store.Read(func(st *state.State) { isOpen = st.Lightbox.Open })
	if isOpen {
		t.Fatal("expected 关闭 button to close Lightbox")
	}
}
