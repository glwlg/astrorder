// Package lightbox implements the full-viewport image gallery preview overlay
// (zoom, drag pan, keyboard navigation, async byte loading, clipboard copy & external open)
// for the Astrorder MyGo workbench.
package lightbox

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	maxCachedImages = 24
	zoomStep        = float32(0.25)
	minZoom         = float32(0.5)
	maxZoom         = float32(4.0)
	topBarHeight    = float32(52)
)

type imageLoadStatus uint8

const (
	statusIdle imageLoadStatus = iota
	statusLoading
	statusReady
	statusError
)

type cachedImage struct {
	key      string
	status   imageLoadStatus
	bmp      *ui.Bitmap
	src      ui.ImageSource // *ui.Bitmap (primary) or *ui.SVG fallback
	rawBytes []byte
	pngBytes []byte
	width    float32
	height   float32
	errMsg   string
}

// Overlay renders and coordinates the full-viewport Lightbox image gallery modal.
type Overlay struct {
	store  *state.Store
	client *api.Client

	// Platform action hooks (default to mygo.Shell / mygo.Clipboard; overridable in unit tests).
	openExternalFn func(url string, svc ui.Services) error
	copyImageFn    func(pngBytes []byte, svc ui.Services) error

	mu         sync.Mutex
	cache      map[string]*cachedImage
	cacheOrder []string
}

// New constructs a Lightbox Overlay bound to store and client.
func New(store *state.Store, client *api.Client) *Overlay {
	return &Overlay{
		store:          store,
		client:         client,
		openExternalFn: defaultOpenExternal,
		copyImageFn:    defaultCopyImage,
		cache:          make(map[string]*cachedImage),
	}
}

type lightboxSnapshot struct {
	open   bool
	dark   bool
	images []state.LightboxImage
	index  int
	zoom   float32
	panX   float32
	panY   float32
}

func (o *Overlay) snapshot() lightboxSnapshot {
	var snap lightboxSnapshot
	if o.store == nil {
		return snap
	}
	o.store.Read(func(st *state.State) {
		snap.open = st.Lightbox.Open
		snap.dark = st.Dark
		snap.index = st.Lightbox.Index
		snap.zoom = st.Lightbox.Zoom
		snap.panX = st.Lightbox.PanX
		snap.panY = st.Lightbox.PanY
		if len(st.Lightbox.Images) > 0 {
			snap.images = append([]state.LightboxImage(nil), st.Lightbox.Images...)
		}
	})
	if snap.zoom <= 0 {
		snap.zoom = 1.0
	}
	if snap.index < 0 {
		snap.index = 0
	}
	if len(snap.images) > 0 && snap.index >= len(snap.images) {
		snap.index = len(snap.images) - 1
	}
	return snap
}

// View renders the full-viewport ui.Overlay modal when store.Lightbox.Open is true.
// Renders nothing (0px layout shift) while closed.
func (o *Overlay) View(c *ui.Context) {
	if o == nil || o.store == nil {
		return
	}
	snap := o.snapshot()
	if !snap.open || len(snap.images) == 0 {
		return
	}

	pal := theme.For(snap.dark)
	svc := c.Services()
	winW, winH := c.Size()
	if winW <= 0 {
		winW = 960
	}
	if winH <= 0 {
		winH = 640
	}

	cur := snap.images[snap.index]
	entry := o.ensureImage(cur, svc)

	ui.Overlay(c, func() {
		backdrop := ui.Box(c).
			Key("lightbox-backdrop").
			Absolute().
			Left(0).
			Top(0).
			Right(0).
			Bottom(0).
			Background(pal.OverlayBackdrop).
			Modal().
			Role(ui.RoleDialog).
			Label("图片灯箱预览")

		// Wheel & pinch zoom directly on the viewport.
		backdrop.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputZoom:
				if ev.Scale > 0 && ev.Scale != 1 {
					o.setZoom(snap.zoom * ev.Scale)
					return true
				}
			case ui.InputScroll:
				if ev.DY != 0 {
					delta := zoomStep
					if ev.DY > 0 {
						delta = -zoomStep
					}
					o.store.LightboxZoom(delta)
					return true
				}
			}
			return false
		})

		// Global overlay keyboard navigation while open.
		switch {
		case backdrop.OverlayShortcut(0, ui.KeyEscape), backdrop.OverlayShortcut(0, ui.KeyBack):
			o.store.CloseLightbox()
			return
		case backdrop.OverlayShortcut(0, ui.KeyLeft):
			if len(snap.images) > 1 {
				o.store.LightboxStep(-1)
			}
		case backdrop.OverlayShortcut(0, ui.KeyRight):
			if len(snap.images) > 1 {
				o.store.LightboxStep(1)
			}
		case backdrop.OverlayShortcut(0, ui.KeyEqual), backdrop.OverlayShortcut(ui.Shift, ui.KeyEqual):
			o.store.LightboxZoom(zoomStep)
		case backdrop.OverlayShortcut(0, ui.KeyMinus):
			o.store.LightboxZoom(-zoomStep)
		case backdrop.OverlayShortcut(0, ui.Key0):
			o.resetView()
		}

		// Clicking empty backdrop closes the Lightbox cleanly.
		if backdrop.Clicked() {
			o.store.CloseLightbox()
			return
		}

		backdrop.Children(func() {
			// Main centered image viewport (behind floating top bar & gallery arrows).
			o.renderStage(c, pal, snap, cur, entry, winW, winH, svc)

			// Floating gallery prev/next arrows when multiple images exist.
			if len(snap.images) > 1 {
				o.renderGalleryArrows(c, pal)
			}

			// Floating top translucent control bar.
			o.renderTopBar(c, pal, snap, cur, entry, svc)

			// Optional bottom caption & image dimensions pill.
			o.renderBottomCaption(c, cur, entry)
		})
	})
}

func (o *Overlay) renderTopBar(
	c *ui.Context,
	pal theme.Palette,
	snap lightboxSnapshot,
	cur state.LightboxImage,
	entry *cachedImage,
	svc ui.Services,
) {
	barBg := ui.RGBA(18, 20, 25, 0.80)
	barBorder := ui.RGBA(255, 255, 255, 0.12)
	fg := ui.Hex("#F5F4F0")
	fgMuted := ui.Hex("#B8BCC6")

	bar := ui.Row(c).
		Key("lightbox-topbar").
		Absolute().
		Left(0).
		Top(0).
		Right(0).
		Height(topBarHeight).
		Padding(0, 14).
		Gap(10).
		AlignItems(ui.Center).
		Background(barBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(barBorder)

	// Absorb clicks on the top bar so they don't bubble to backdrop close.
	_ = bar.Clicked()

	bar.Children(func() {
		// Left: image icon + title + gallery counter (e.g. "1 / 3").
		ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			if svg := theme.Icon("image"); svg != nil {
				ui.Icon(c, svg).FontSize(15).TextColor(pal.Orange)
			}
			ui.Text(c, imageTitle(cur)).
				FontSize(13.5).
				FontWeight(600).
				TextColor(fg).
				NoWrap().
				TruncateMiddle().
				Shrink(1)

			// Gallery counter badge.
			ui.Box(c).
				Key("lightbox-counter").
				Padding(2, 8).
				Radius(99).
				Background(ui.RGBA(255, 255, 255, 0.12)).
				Shrink(0).
				Children(func() {
					ui.Text(c, fmt.Sprintf("%d / %d", snap.index+1, len(snap.images))).
						Font("monospace").
						FontSize(11.5).
						FontWeight(600).
						TextColor(fgMuted).
						NoWrap()
				})
		})

		// Center/Right: Zoom controls (-, 100%, +, 适应).
		ui.Row(c).
			Key("lightbox-zoom-controls").
			Padding(3, 4).
			Gap(2).
			AlignItems(ui.Center).
			Radius(8).
			Background(ui.RGBA(255, 255, 255, 0.08)).
			Border(1, ui.RGBA(255, 255, 255, 0.12)).
			Shrink(0).
			Children(func() {
				zoomOutBtn := topBarButton(c, "zoom-out", "", "缩小", "缩小 (-)")
				if zoomOutBtn.Clicked() {
					o.store.LightboxZoom(-zoomStep)
				}

				pctText := fmt.Sprintf("%d%%", int(math.Round(float64(snap.zoom)*100)))
				pctBtn := topBarButton(c, "", pctText, "重置缩放", "重置为 100% (0)")
				if pctBtn.Clicked() {
					o.resetView()
				}

				zoomInBtn := topBarButton(c, "zoom-in", "", "放大", "放大 (+)")
				if zoomInBtn.Clicked() {
					o.store.LightboxZoom(zoomStep)
				}

				fitBtn := topBarButton(c, "maximize", "适应", "适应", "适应窗口大小 (0)")
				if fitBtn.Clicked() {
					o.resetView()
				}
			})

		// Copy & Open Original actions.
		copyBtn := topBarButton(c, "copy", "复制", "复制", "复制图片到剪贴板")
		if copyBtn.Clicked() {
			o.handleCopy(cur, entry, svc)
		}

		if strings.TrimSpace(cur.URL) != "" {
			openBtn := topBarButton(c, "external-link", "打开原图", "打开原图", "在默认浏览器打开原图")
			if openBtn.Clicked() {
				o.handleOpenOriginal(cur, svc)
			}
		}

		// Close button (×).
		closeBtn := topBarButton(c, "x", "", "关闭", "关闭预览 (Esc)")
		if closeBtn.Clicked() {
			o.store.CloseLightbox()
		}
	})
}

func topBarButton(c *ui.Context, iconName, text, label, tooltip string) ui.Element {
	btn := ui.Row(c).
		Height(28).
		Padding(0, 8).
		Gap(5).
		AlignItems(ui.Center).
		Center().
		Radius(6).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(label).
		Shrink(0)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	if btn.Hovered() {
		btn.Background(ui.RGBA(255, 255, 255, 0.16))
	}
	fg := ui.Hex("#F5F4F0")
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(c, svg).FontSize(14).TextColor(fg)
			}
		}
		if text != "" {
			ui.Text(c, text).FontSize(12).FontWeight(560).TextColor(fg).NoWrap()
		}
	})
	return btn
}

func (o *Overlay) renderStage(
	c *ui.Context,
	pal theme.Palette,
	snap lightboxSnapshot,
	cur state.LightboxImage,
	entry *cachedImage,
	winW, winH float32,
	svc ui.Services,
) {
	// Stage spans below the top bar; PassThrough allows empty space around the image
	// to click through to the backdrop for click-outside dismiss.
	stage := ui.Box(c).
		Key("lightbox-stage").
		Absolute().
		Left(0).
		Top(topBarHeight).
		Right(0).
		Bottom(0).
		Center().
		Clip().
		PassThrough()

	stage.Children(func() {
		switch {
		case entry == nil || entry.status == statusLoading:
			card := ui.Column(c).
				Padding(20, 26).
				Gap(10).
				Center().
				Radius(12).
				Background(ui.RGBA(18, 20, 25, 0.82)).
				Border(1, ui.RGBA(255, 255, 255, 0.12))
			_ = card.Clicked()
			card.Children(func() {
				theme.LiveSpinner(c, pal, 24)
				ui.Text(c, "正在加载图片...").FontSize(13).TextColor(ui.Hex("#ECEBE6"))
			})

		case entry.status == statusError || entry.src == nil:
			card := ui.Column(c).
				Padding(20, 28).
				Gap(10).
				Center().
				Radius(12).
				Background(ui.RGBA(24, 26, 32, 0.90)).
				Border(1, ui.RGBA(255, 255, 255, 0.14))
			_ = card.Clicked()
			card.Children(func() {
				if svg := theme.Icon("alert-triangle"); svg != nil {
					ui.Icon(c, svg).FontSize(24).TextColor(pal.Red)
				}
				errTxt := "图片加载失败"
				if entry != nil && entry.errMsg != "" {
					errTxt = entry.errMsg
				}
				ui.Text(c, errTxt).FontSize(13).TextColor(ui.Hex("#ECEBE6"))
				retry := topBarButton(c, "refresh", "重新加载", "重新加载", "重试加载当前图片")
				retry.Background(ui.RGBA(255, 255, 255, 0.12))
				if retry.Clicked() {
					o.retryImage(cur, svc)
				}
			})

		default:
			availW := max(160, winW-132)
			availH := max(160, winH-topBarHeight-96)
			baseW, baseH := fitSize(entry.width, entry.height, availW, availH)

			imgBox := ui.Box(c).
				Key("lightbox-image-frame").
				Size(baseW, baseH).
				Radius(6).
				Clip().
				Cursor(ui.CursorGrab).
				Transform(ui.Scaling(snap.zoom, snap.zoom).Then(ui.Translation(snap.panX, snap.panY))).
				Label(imageTitle(cur))

			if dx, dy, dragging := imgBox.Dragged(); dragging {
				imgBox.Cursor(ui.CursorGrabbing)
				if dx != 0 || dy != 0 {
					// Dragged reports deltas in imgBox's scaled local axes; multiply by zoom
					// so pan stays 1:1 with pointer motion in viewport DIPs.
					o.store.Update(func(st *state.State) {
						st.Lightbox.PanX += dx * snap.zoom
						st.Lightbox.PanY += dy * snap.zoom
					})
				}
			}
			if imgBox.DoubleClicked() {
				if snap.zoom > 1.05 {
					o.resetView()
				} else {
					o.setZoom(2.0)
				}
			}
			// Absorb clicks on the image so clicking it does not close the backdrop.
			_ = imgBox.Clicked()

			imgBox.Children(func() {
				ui.Image(c, entry.src).Size(baseW, baseH).Fit(ui.Contain)
			})
		}
	})
}

func (o *Overlay) renderGalleryArrows(c *ui.Context, pal theme.Palette) {
	makeArrow := func(key, iconName, label string, delta int) ui.Element {
		btn := ui.Box(c).
			Key(key).
			Size(44, 44).
			Center().
			Radius(22).
			Background(ui.RGBA(18, 20, 25, 0.72)).
			Border(1, ui.RGBA(255, 255, 255, 0.16)).
			Cursor(ui.CursorPointer).
			Role(ui.RoleButton).
			Label(label)
		if btn.Hovered() {
			btn.Background(pal.Orange.Alpha(0.9))
		}
		btn.Children(func() {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(c, svg).FontSize(20).TextColor(ui.Hex("#FFFFFF"))
			}
		})
		if btn.Clicked() {
			o.store.LightboxStep(delta)
		}
		return btn
	}

	// Left arrow container.
	ui.Box(c).
		Absolute().
		Left(18).
		Top(topBarHeight).
		Bottom(0).
		Center().
		PassThrough().
		Children(func() {
			makeArrow("lightbox-prev", "chevron-left", "上一张", -1)
		})

	// Right arrow container.
	ui.Box(c).
		Absolute().
		Right(18).
		Top(topBarHeight).
		Bottom(0).
		Center().
		PassThrough().
		Children(func() {
			makeArrow("lightbox-next", "chevron-right", "下一张", 1)
		})
}

func (o *Overlay) renderBottomCaption(c *ui.Context, cur state.LightboxImage, entry *cachedImage) {
	caption := strings.TrimSpace(cur.Caption)
	dims := ""
	if entry != nil && entry.status == statusReady && entry.width > 0 && entry.height > 0 {
		dims = fmt.Sprintf("%d × %d px", int(entry.width), int(entry.height))
	}
	if caption == "" && dims == "" {
		return
	}

	ui.Row(c).
		Absolute().
		Left(0).
		Right(0).
		Bottom(16).
		Justify(ui.Center).
		PassThrough().
		Children(func() {
			pill := ui.Row(c).
				Padding(6, 14).
				Gap(10).
				AlignItems(ui.Center).
				Radius(99).
				Background(ui.RGBA(16, 18, 23, 0.78)).
				Border(1, ui.RGBA(255, 255, 255, 0.12))
			_ = pill.Clicked()
			pill.Children(func() {
				if caption != "" {
					ui.Text(c, caption).FontSize(12.5).TextColor(ui.Hex("#F5F4F0")).NoWrap().Ellipsis("…").MaxWidth(480)
				}
				if dims != "" {
					ui.Text(c, dims).Font("monospace").FontSize(11).TextColor(ui.Hex("#A4A6AC")).NoWrap()
				}
			})
		})
}

func (o *Overlay) resetView() {
	o.store.Update(func(st *state.State) {
		if !st.Lightbox.Open {
			return
		}
		st.Lightbox.Zoom = 1.0
		st.Lightbox.PanX = 0
		st.Lightbox.PanY = 0
	})
}

func (o *Overlay) setZoom(z float32) {
	if z < minZoom {
		z = minZoom
	}
	if z > maxZoom {
		z = maxZoom
	}
	o.store.Update(func(st *state.State) {
		if !st.Lightbox.Open {
			return
		}
		st.Lightbox.Zoom = z
	})
}

func (o *Overlay) handleCopy(cur state.LightboxImage, entry *cachedImage, svc ui.Services) {
	if entry != nil && len(entry.rawBytes) > 0 {
		pngData, err := ensurePNG(entry)
		if err == nil && len(pngData) > 0 {
			fn := o.copyImageFn
			if fn == nil {
				fn = defaultCopyImage
			}
			if err := fn(pngData, svc); err == nil {
				o.store.PushToast("已复制图片到剪贴板", state.ToastSuccess, 2*time.Second)
				return
			}
		}
	}
	if target := o.resolvedURL(cur); target != "" {
		svc.WriteClipboard(target)
		o.store.PushToast("已复制图片链接", state.ToastInfo, 2*time.Second)
	}
}

func (o *Overlay) handleOpenOriginal(cur state.LightboxImage, svc ui.Services) {
	target := o.resolvedURL(cur)
	if target == "" {
		return
	}
	fn := o.openExternalFn
	if fn == nil {
		fn = defaultOpenExternal
	}
	if err := fn(target, svc); err != nil {
		o.store.PushToast("无法打开原图: "+err.Error(), state.ToastWarning, 3*time.Second)
	}
}

func (o *Overlay) resolvedURL(cur state.LightboxImage) string {
	u := strings.TrimSpace(cur.URL)
	if u == "" {
		return ""
	}
	if o.client != nil {
		return o.client.ResolveURL(u)
	}
	return u
}

func (o *Overlay) cacheKeyFor(img state.LightboxImage) string {
	if len(img.Bytes) > 0 {
		h := fnv.New64a()
		_, _ = h.Write(img.Bytes)
		return fmt.Sprintf("bytes:%x:%s", h.Sum64(), img.Name)
	}
	return "url:" + strings.TrimSpace(img.URL)
}

func (o *Overlay) ensureImage(img state.LightboxImage, svc ui.Services) *cachedImage {
	key := o.cacheKeyFor(img)

	o.mu.Lock()
	if existing, ok := o.cache[key]; ok {
		cp := *existing
		o.mu.Unlock()
		return &cp
	}

	// Fast path: raw bytes already provided in LightboxImage.Bytes.
	if len(img.Bytes) > 0 {
		entry := decodeBytesEntry(key, img.Bytes)
		o.putCacheLocked(key, entry)
		cp := *entry
		o.mu.Unlock()
		return &cp
	}

	// Missing URL or missing client.
	if strings.TrimSpace(img.URL) == "" || o.client == nil {
		entry := &cachedImage{
			key:    key,
			status: statusError,
			errMsg: "图片地址不可用",
		}
		o.putCacheLocked(key, entry)
		cp := *entry
		o.mu.Unlock()
		return &cp
	}

	// Start async fetch via client.FetchBytes.
	loading := &cachedImage{
		key:    key,
		status: statusLoading,
	}
	o.putCacheLocked(key, loading)
	cp := *loading
	o.mu.Unlock()

	go o.fetchAndDecode(key, img.URL, svc)
	return &cp
}

func (o *Overlay) retryImage(img state.LightboxImage, svc ui.Services) {
	key := o.cacheKeyFor(img)
	o.mu.Lock()
	delete(o.cache, key)
	o.mu.Unlock()
	_ = o.ensureImage(img, svc)
	svc.Invalidate()
}

func (o *Overlay) fetchAndDecode(key, imgURL string, svc ui.Services) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := o.client.FetchBytes(ctx, imgURL)
	var result *cachedImage
	if err != nil {
		result = &cachedImage{
			key:    key,
			status: statusError,
			errMsg: "图片加载失败: " + err.Error(),
		}
	} else {
		result = decodeBytesEntry(key, raw)
	}

	o.mu.Lock()
	o.putCacheLocked(key, result)
	o.mu.Unlock()
	svc.Invalidate()
}

func (o *Overlay) putCacheLocked(key string, entry *cachedImage) {
	if _, exists := o.cache[key]; !exists {
		o.cacheOrder = append(o.cacheOrder, key)
		for len(o.cacheOrder) > maxCachedImages {
			evict := o.cacheOrder[0]
			o.cacheOrder = o.cacheOrder[1:]
			delete(o.cache, evict)
		}
	}
	o.cache[key] = entry
}

func decodeBytesEntry(key string, raw []byte) *cachedImage {
	if len(raw) == 0 {
		return &cachedImage{key: key, status: statusError, errMsg: "图片内容为空"}
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err == nil && bmp != nil {
		w, h := ui.ImageSize(bmp)
		return &cachedImage{
			key:      key,
			status:   statusReady,
			bmp:      bmp,
			src:      bmp,
			rawBytes: append([]byte(nil), raw...),
			width:    w,
			height:   h,
		}
	}
	// Fallback to SVG image source if the bytes represent an SVG.
	if src, imgErr := ui.DecodeImage(raw); imgErr == nil && src != nil {
		w, h := ui.ImageSize(src)
		return &cachedImage{
			key:      key,
			status:   statusReady,
			src:      src,
			rawBytes: append([]byte(nil), raw...),
			width:    w,
			height:   h,
		}
	}
	return &cachedImage{
		key:    key,
		status: statusError,
		errMsg: "图片解码失败: " + err.Error(),
	}
}

func ensurePNG(entry *cachedImage) ([]byte, error) {
	if len(entry.pngBytes) > 0 {
		return entry.pngBytes, nil
	}
	if len(entry.rawBytes) == 0 {
		return nil, fmt.Errorf("empty image bytes")
	}
	// Already a valid PNG?
	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if len(entry.rawBytes) >= 8 && bytes.Equal(entry.rawBytes[:8], pngSig) {
		entry.pngBytes = entry.rawBytes
		return entry.pngBytes, nil
	}
	img, _, err := image.Decode(bytes.NewReader(entry.rawBytes))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	entry.pngBytes = buf.Bytes()
	return entry.pngBytes, nil
}

func fitSize(imgW, imgH, availW, availH float32) (float32, float32) {
	if imgW <= 0 || imgH <= 0 {
		return min(availW, 480), min(availH, 360)
	}
	scale := min(availW/imgW, availH/imgH)
	if scale > 1.0 {
		// Keep small crisp images at 1:1 natural DIP size unless zoomed in.
		scale = 1.0
	}
	w := max(1, imgW*scale)
	h := max(1, imgH*scale)
	return w, h
}

func imageTitle(img state.LightboxImage) string {
	if s := strings.TrimSpace(img.Name); s != "" {
		return s
	}
	if s := strings.TrimSpace(img.Caption); s != "" {
		return s
	}
	if raw := strings.TrimSpace(img.URL); raw != "" {
		if u, err := url.Parse(raw); err == nil && u.Path != "" {
			if base := path.Base(u.Path); base != "" && base != "/" && base != "." {
				return base
			}
		}
		return raw
	}
	return "图片预览"
}

func defaultOpenExternal(targetURL string, svc ui.Services) (err error) {
	defer func() {
		if r := recover(); r != nil {
			// Fallback when running under headless ui.Tester (mygo.App not initialized).
			svc.OpenURL(targetURL)
			err = nil
		}
	}()
	return mygo.Shell.OpenExternal(targetURL)
}

func defaultCopyImage(pngBytes []byte, svc ui.Services) (err error) {
	defer func() {
		if r := recover(); r != nil {
			// Headless ui.Tester has no running mygo.App loop; write through Services instead.
			svc.WriteClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
			err = nil
		}
	}()
	if err = mygo.Clipboard.WriteImage(pngBytes); err != nil {
		// Fall back to window Services clipboard (e.g. WASM or unstarted loop).
		svc.WriteClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
		return nil
	}
	return nil
}
