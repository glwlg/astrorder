package sidecar

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

func TestImageViewerIgnoresBareKeyRWhileTypingInTextInput(t *testing.T) {
	demoPNG := makeSidecarDemoPNG(t, 160, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/files/raw" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(demoPNG)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	store := newSeededStore()
	store.SetSidecarWidth(520)
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)

	const imgPath = "/ws/demo/shot.png"
	panel.OpenFile(imgPath)

	ui.TakeTurn(t)
	chatDraft := ui.NewSignal("")
	tt := ui.NewTester(func() {
		c := ui.Current()
		store.BindUIContext(c)
		theme.BindWindowTheme(c, store.DarkSig())
		pal := theme.For(false)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.CanvasBg)).Children(func() {
			ui.Column().Style(s.Width(400), s.Height(s.Fill), s.Padding(12)).Children(func() {
				ui.TextInput(chatDraft).Key("mock-chat-composer").
					Style(s.Width(s.Fill), s.Height(36)).
					Label("聊天输入框")
			})
			panel.View()
		})
	}, 1100, 760)
	t.Cleanup(tt.Close)
	t.Cleanup(func() {
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("mygo 1.0 Untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("mygo 1.0 OwnedWrites violations: %v", ow)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Errorf("mygo 1.0 StaticEffects warnings: %v", se)
		}
		if dm := tt.DisposedMemos(); len(dm) > 0 {
			t.Errorf("mygo 1.0 DisposedMemos warnings: %v", dm)
		}
	})

	waitUntil(t, tt, store, "image decoded", func() bool {
		return tt.HasText("160×100")
	})

	// Focus the mock Chat Composer input and type a word containing multiple 'r' keys.
	if err := tt.Click("聊天输入框"); err != nil {
		t.Fatalf("focus 聊天输入框: %v", err)
	}
	tt.Type("refactor")
	tt.Key(0, ui.KeyR)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyR) // Even modified shortcut MUST NOT fire while focus is in chat input!
	tt.Frame()

	if got := chatDraft.Peek(); got != "refactor" {
		t.Fatalf("expected chat composer to receive full typed text without KeyR hijack, got %q", got)
	}
	if panel.imageRotMap[imgPath] != 0 {
		t.Fatalf("typing 'r' or pressing Cmd+Shift+R in chat composer must NEVER rotate image; got deg=%d", panel.imageRotMap[imgPath])
	}

	// Even when focusing inside the image viewer (clicking 适应 toolbar button), bare unmodified KeyR must NOT rotate.
	if err := tt.Click("适应"); err != nil {
		t.Fatalf("focus inside image viewer via 适应 button: %v", err)
	}
	tt.Key(0, ui.KeyR)
	tt.Frame()
	if panel.imageRotMap[imgPath] != 0 {
		t.Fatalf("bare unmodified KeyR must NOT rotate image; got deg=%d", panel.imageRotMap[imgPath])
	}
}

func TestImageViewerFocusedShortcutAndAsyncRotationDoesNotBlockUI(t *testing.T) {
	demoPNG := makeSidecarDemoPNG(t, 240, 120)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/files/raw" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(demoPNG)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	origRotateFn := imageRotateComputeFn
	t.Cleanup(func() {
		imageRotateComputeFn = origRotateFn
	})

	startedCh := make(chan struct{}, 2)
	releaseCh := make(chan struct{})
	var computeCalls atomic.Int32
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() { close(releaseCh) })
	}
	t.Cleanup(release)

	imageRotateComputeFn = func(rawBytes []byte, deg int) (*ui.Bitmap, int, int, bool) {
		computeCalls.Add(1)
		select {
		case startedCh <- struct{}{}:
		default:
		}
		<-releaseCh
		return origRotateFn(rawBytes, deg)
	}

	store := newSeededStore()
	store.SetSidecarWidth(620)
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	panel := New(store, client)

	const imgPath = "/ws/demo/wide.png"
	panel.OpenFile(imgPath)

	tt := makePanelTester(t, store, panel, 1200, 780)
	waitUntil(t, tt, store, "wide.png decoded", func() bool {
		return tt.HasText("240×120")
	})

	// Focus inside the image viewer (clicking empty corner of the stage) and press Cmd/Ctrl+Shift+R.
	stageRect, ok := tt.Find("图片画布 wide.png")
	if !ok {
		t.Fatalf("expected 图片画布 wide.png bounds")
	}
	tt.ClickAt(ui.Point{X: stageRect.X + 6, Y: stageRect.Y + 6})

	// Calling tt.Key(ui.Cmd|ui.Shift, ui.KeyR) settles the frame synchronously — it MUST NOT block
	// while the background pixel rotation goroutine is still paused on releaseCh!
	keyDone := make(chan struct{})
	go func() {
		tt.Key(ui.Cmd|ui.Shift, ui.KeyR)
		close(keyDone)
	}()
	select {
	case <-keyDone:
	case <-time.After(1 * time.Second):
		t.Fatal("renderImageViewerTab blocked main UI thread waiting for pixel rotation!")
	}

	if panel.imageRotMap[imgPath] != 90 || !tt.HasText("旋转 90°") {
		t.Fatalf("expected Cmd/Ctrl+Shift+R on focused image viewer to set 90 deg, got deg=%d", panel.imageRotMap[imgPath])
	}

	// Background goroutine should be running asynchronously now.
	select {
	case <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected async rotation goroutine to start")
	}

	// Release background rotation and verify rotated bitmap & swapped dimensions land safely.
	release()
	waitUntil(t, tt, store, "async rotated bitmap cached", func() bool {
		panel.mu.Lock()
		defer panel.mu.Unlock()
		entry := panel.imageCache[imgPath]
		return entry != nil && entry.rotatedDims[90] == [2]int{120, 240} && entry.rotatedBmps[90] != nil
	})
	if got := computeCalls.Load(); got != 1 {
		t.Fatalf("expected single background rotation computation (cached afterward), got %d", got)
	}
}
