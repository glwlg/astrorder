package sidecar

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	sidecarImageMaxBytes = int64(12 * 1024 * 1024)
	sidecarMinImageZoom  = float32(0.25)
	sidecarMaxImageZoom  = float32(4.0)
	sidecarImageZoomStep = float32(0.25)
)

type sidecarImageEntry struct {
	bmp         *ui.Bitmap
	rawBytes    []byte
	width       int
	height      int
	byteSize    int64
	format      string
	errMsg      string
	rotatedBmps map[int]*ui.Bitmap // guarded by Panel.mu
	rotatedDims map[int][2]int     // guarded by Panel.mu
	rotPending  map[int]bool       // guarded by Panel.mu
	rotFallback map[int]bool       // guarded by Panel.mu
}

func normalizeRotDeg(deg int) int {
	d := ((deg % 360) + 360) % 360
	switch d {
	case 90, 180, 270:
		return d
	default:
		return 0
	}
}

func toRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok && rgba.Bounds().Min == (image.Point{}) {
		return rgba
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func rotateRGBA90CW(src image.Image, steps int) *image.RGBA {
	rgba := toRGBA(src)
	sw, sh := rgba.Bounds().Dx(), rgba.Bounds().Dy()
	steps = ((steps % 4) + 4) % 4
	sPix := rgba.Pix
	sStride := rgba.Stride
	switch steps {
	case 1: // 90 deg CW
		dst := image.NewRGBA(image.Rect(0, 0, sh, sw))
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < sh; y++ {
			sRow := y * sStride
			dx := sh - 1 - y
			for x := 0; x < sw; x++ {
				si := sRow + x*4
				di := x*dStride + dx*4
				dPix[di] = sPix[si]
				dPix[di+1] = sPix[si+1]
				dPix[di+2] = sPix[si+2]
				dPix[di+3] = sPix[si+3]
			}
		}
		return dst
	case 2: // 180 deg
		dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < sh; y++ {
			sRow := y * sStride
			dRow := (sh - 1 - y) * dStride
			for x := 0; x < sw; x++ {
				si := sRow + x*4
				di := dRow + (sw-1-x)*4
				dPix[di] = sPix[si]
				dPix[di+1] = sPix[si+1]
				dPix[di+2] = sPix[si+2]
				dPix[di+3] = sPix[si+3]
			}
		}
		return dst
	case 3: // 270 deg CW (90 CCW)
		dst := image.NewRGBA(image.Rect(0, 0, sh, sw))
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < sh; y++ {
			sRow := y * sStride
			for x := 0; x < sw; x++ {
				si := sRow + x*4
				di := (sw-1-x)*dStride + y*4
				dPix[di] = sPix[si]
				dPix[di+1] = sPix[si+1]
				dPix[di+2] = sPix[si+2]
				dPix[di+3] = sPix[si+3]
			}
		}
		return dst
	default:
		dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
		copy(dst.Pix, sPix)
		return dst
	}
}

// imageRotateComputeFn decodes rawBytes, rotates by deg in {90,180,270}, and builds a *ui.Bitmap
// directly from RGBA pixels (zero PNG re-encode roundtrip). Overridable in unit tests.
var imageRotateComputeFn = computeRotatedBitmap

func computeRotatedBitmap(rawBytes []byte, deg int) (*ui.Bitmap, int, int, bool) {
	deg = normalizeRotDeg(deg)
	if deg == 0 || len(rawBytes) == 0 {
		return nil, 0, 0, false
	}
	srcImg, _, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, 0, 0, false
	}
	rotImg := rotateRGBA90CW(srcImg, deg/90)
	rotBmp := ui.NewBitmap(rotImg)
	if rotBmp == nil {
		return nil, 0, 0, false
	}
	return rotBmp, rotImg.Bounds().Dx(), rotImg.Bounds().Dy(), true
}

// rotatedBitmapOrScheduleAsync returns a cached rotated *ui.Bitmap for deg in {0, 90, 180, 270}
// without ever performing pixel decode/rotation on the main UI thread. On cache miss, it launches
// a background goroutine to rotate the pixels and immediately falls back to GPU s.Rotate.
func (p *Panel) rotatedBitmapOrScheduleAsync(entry *sidecarImageEntry, deg int) (bmp *ui.Bitmap, w, h int, cssFallback bool, rotating bool) {
	if entry == nil || entry.bmp == nil {
		return nil, 0, 0, false, false
	}
	deg = normalizeRotDeg(deg)
	if deg == 0 {
		return entry.bmp, entry.width, entry.height, false, false
	}

	p.mu.Lock()
	if entry.rotatedBmps != nil {
		if cached, ok := entry.rotatedBmps[deg]; ok && cached != nil {
			dims := entry.rotatedDims[deg]
			p.mu.Unlock()
			return cached, dims[0], dims[1], false, false
		}
	}
	if entry.rotFallback != nil && entry.rotFallback[deg] {
		p.mu.Unlock()
		return entry.bmp, entry.width, entry.height, true, false
	}
	shouldStart := entry.rotPending == nil || !entry.rotPending[deg]
	if shouldStart {
		if entry.rotPending == nil {
			entry.rotPending = make(map[int]bool)
		}
		entry.rotPending[deg] = true
	}
	rawBytes := entry.rawBytes
	computeFn := imageRotateComputeFn
	p.mu.Unlock()

	if shouldStart {
		go func(target *sidecarImageEntry, raw []byte, targetDeg int) {
			rotBmp, rw, rh, ok := computeFn(raw, targetDeg)
			p.mu.Lock()
			delete(target.rotPending, targetDeg)
			if ok && rotBmp != nil {
				if target.rotatedBmps == nil {
					target.rotatedBmps = make(map[int]*ui.Bitmap)
					target.rotatedDims = make(map[int][2]int)
				}
				target.rotatedBmps[targetDeg] = rotBmp
				target.rotatedDims[targetDeg] = [2]int{rw, rh}
			} else {
				if target.rotFallback == nil {
					target.rotFallback = make(map[int]bool)
				}
				target.rotFallback[targetDeg] = true
			}
			p.mu.Unlock()
			p.localRev().Notify()
		}(entry, rawBytes, deg)
	}

	return entry.bmp, entry.width, entry.height, true, true
}

// isImageFile reports whether filePath has a natively previewable raster image extension.
func isImageFile(filePath string) bool {
	clean := strings.TrimSpace(filePath)
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(clean, `\`, "/")))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
		return true
	default:
		return false
	}
}

func imageFormatLabel(filePath string) string {
	clean := strings.TrimSpace(filePath)
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	ext := strings.ToUpper(strings.TrimPrefix(path.Ext(strings.ReplaceAll(clean, `\`, "/")), "."))
	if ext == "JPG" {
		return "JPEG"
	}
	if ext == "" {
		return "IMAGE"
	}
	return ext
}

// SetOnOpenLightbox attaches an optional Lightbox callback for the native Sidecar Image Viewer.
// When nil, clicking an image falls back directly to store.OpenLightbox.
func (p *Panel) SetOnOpenLightbox(fn func(imgs []state.LightboxImage, idx int)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.onOpenLightbox = fn
	p.mu.Unlock()
}

func (p *Panel) openImageLightbox(filePath, fullPath string, entry *sidecarImageEntry) {
	if p == nil || entry == nil || len(entry.rawBytes) == 0 {
		return
	}
	imgs := []state.LightboxImage{
		{
			Name:    pathBase(filePath),
			Caption: fullPath,
			Bytes:   append([]byte(nil), entry.rawBytes...),
		},
	}
	p.mu.Lock()
	cb := p.onOpenLightbox
	p.mu.Unlock()
	if cb != nil {
		cb(imgs, 0)
		return
	}
	if p.store != nil {
		p.store.OpenLightbox(imgs, 0)
	}
}

func (p *Panel) fetchImageFile(snap panelSnapshot, filePath string) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	p.mu.Lock()
	p.imageLoadingMap[filePath] = true
	p.imageRequested[filePath] = true
	p.mu.Unlock()
	p.localRev().Notify()

	if !p.canFetch() {
		// Offline/local fallback: attempt direct filesystem read for absolute paths.
		go func() {
			var raw []byte
			var err error
			if filepath.IsAbs(fullPath) {
				raw, err = os.ReadFile(fullPath)
			} else {
				err = fmt.Errorf("未连接后端服务，无法读取图片")
			}
			p.finishImageFetch(filePath, raw, err)
		}()
		return
	}

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		raw, _, err := p.client.ReadFileBytes(ctx, fullPath, snap.sessionID, snap.connectionID, sidecarImageMaxBytes)
		p.finishImageFetch(filePath, raw, err)
	}()
}

func (p *Panel) finishImageFetch(filePath string, raw []byte, err error) {
	entry := &sidecarImageEntry{
		format: imageFormatLabel(filePath),
	}
	switch {
	case err != nil:
		entry.errMsg = "读取图片失败: " + err.Error()
	case len(raw) == 0:
		entry.errMsg = "图片内容为空"
	default:
		bmp, decErr := ui.DecodeBitmap(raw)
		if decErr != nil || bmp == nil {
			if decErr != nil {
				entry.errMsg = "图片解码失败: " + decErr.Error()
			} else {
				entry.errMsg = "图片解码失败，格式不受支持"
			}
		} else {
			w, h := ui.ImageSize(bmp)
			entry.bmp = bmp
			entry.rawBytes = append([]byte(nil), raw...)
			entry.width = int(math.Round(float64(w)))
			entry.height = int(math.Round(float64(h)))
			entry.byteSize = int64(len(raw))
		}
	}

	p.mu.Lock()
	delete(p.imageLoadingMap, filePath)
	p.imageCache[filePath] = entry
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) ensureImageViewDefaults(filePath string) (fit bool, zoom float32, rotDeg int) {
	if p.imageFitMap == nil {
		p.imageFitMap = make(map[string]bool)
	}
	if p.imageZoomMap == nil {
		p.imageZoomMap = make(map[string]float32)
	}
	if p.imageRotMap == nil {
		p.imageRotMap = make(map[string]int)
	}
	if _, ok := p.imageFitMap[filePath]; !ok {
		p.imageFitMap[filePath] = true
	}
	fit = p.imageFitMap[filePath]
	zoom = p.imageZoomMap[filePath]
	if zoom <= 0 {
		zoom = 1.0
		p.imageZoomMap[filePath] = zoom
	}
	rotDeg = normalizeRotDeg(p.imageRotMap[filePath])
	return fit, zoom, rotDeg
}

// renderImageViewerTab renders the real native Sidecar Image Viewer (1:1 ImageViewer.tsx):
//   - Crisp 40px header with filename, resolution & byte-size badge ("1440×900 · 142 KB"),
//     zoom controls (-, 100%, +, 适应), Lightbox fullscreen button, locate-in-tree, reload, copy path, open.
//   - Centered neutral/checkered transparency stage with smooth Fit/Zoom rendering.
//   - Clicking the preview image opens full-screen Lightbox.
//   - Element-scoped shortcuts (Cmd+=, Cmd+-, Cmd+0, Cmd+Shift+R) active ONLY while viewer/children hold focus.
func (p *Panel) renderImageViewerTab(filePath string, c *ui.Context) {
	// Keep legacy single-file pointer aligned for external inspection helpers.
	p.codePath = filePath
	p.codeBinary = false
	p.codeState = nil
	p.ensureImageViewDefaults(filePath)

	// Trigger initial image load off-build when uncached & unrequested.
	ui.Watch(func() uint64 {
		_ = p.store.ActiveSessionSig().Get()
		return p.localRev().Sig().Get()
	}, func(_, _ uint64) {
		p.mu.Lock()
		entry := p.imageCache[filePath]
		loading := p.imageLoadingMap[filePath]
		requested := p.imageRequested[filePath]
		p.mu.Unlock()
		if entry == nil && !loading && !requested {
			p.fetchImageFile(p.snapshot(), filePath)
		}
	})

	cardBgFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).CardBg }

	viewer := ui.Column().
		Key("sidecar-image-viewer-"+filePath).
		Focusable().
		Label("图片预览容器 "+pathBase(filePath)).
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Background(cardBgFn))

	// Element-scoped shortcuts active ONLY while the Image Viewer container (or a child) holds focus.
	// Never register window-level ui.Shortcut(...) or bare unmodified KeyR so typing in Chat/Search/Editor
	// can never hijack input or rotate images unexpectedly.
	viewer.OnShortcut(ui.Cmd, ui.KeyEqual, func() {
		_, zoom, _ := p.ensureImageViewDefaults(filePath)
		next := zoom + sidecarImageZoomStep
		if next > sidecarMaxImageZoom {
			next = sidecarMaxImageZoom
		}
		p.imageZoomMap[filePath] = next
		p.imageFitMap[filePath] = false
		p.localRev().Bump()
	})
	viewer.OnShortcut(ui.Cmd, ui.KeyMinus, func() {
		_, zoom, _ := p.ensureImageViewDefaults(filePath)
		next := zoom - sidecarImageZoomStep
		if next < sidecarMinImageZoom {
			next = sidecarMinImageZoom
		}
		p.imageZoomMap[filePath] = next
		p.imageFitMap[filePath] = false
		p.localRev().Bump()
	})
	viewer.OnShortcut(ui.Cmd, ui.Key0, func() {
		p.imageFitMap[filePath] = true
		p.imageZoomMap[filePath] = 1.0
		p.localRev().Bump()
	})
	viewer.OnShortcut(ui.Cmd|ui.Shift, ui.KeyR, func() {
		_, _, rotDeg := p.ensureImageViewDefaults(filePath)
		p.imageRotMap[filePath] = normalizeRotDeg(rotDeg + 90)
		p.localRev().Bump()
	})

	viewer.Children(func() {
		// 1. Crisp 40px Image Viewer Toolbar (reactive)
		ui.Dynamic(func() {
			pal := theme.For(p.store.DarkSig().Get())
			_ = p.store.ActiveSessionSig().Get()
			p.localRev().Track()

			snap := p.snapshot()
			fullPath := resolveFullPath(snap.workspace, filePath)
			p.mu.Lock()
			entry := p.imageCache[filePath]
			p.mu.Unlock()

			fit, zoom, rotDeg := p.ensureImageViewDefaults(filePath)
			metaBadge := ""
			if entry != nil && entry.bmp != nil && entry.width > 0 && entry.height > 0 {
				metaBadge = fmt.Sprintf("%d×%d · %s", entry.width, entry.height, formatImageByteSize(entry.byteSize))
			}

			ui.Row().
				Key("sidecar-image-toolbar").
				Style(s.Height(40), s.Width(s.Fill), s.Padding(0, 8), s.Gap(4), s.Align(s.Center), s.Background(pal.CardBg), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					// Left: icon + filename (cleanly ellipsized when toolbar is narrow) + meta badge.
					ui.Row().
						Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).
						Children(func() {
							if svg := theme.Icon("image"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(14), s.TextColor(pal.Violet), s.NoShrink(true))
							}

							ui.Text(pathBase(filePath)).
								Style(s.FontSize(12.5), s.FontWeight(620), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0)).
								Tooltip(fullPath)

							if metaBadge != "" {
								ui.Box().
									Key("sidecar-image-meta-badge").
									Style(s.Padding(1.5, 6), s.Radius(5), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true)).
									Children(func() {
										ui.Text(metaBadge).
											Style(s.Font("monospace"), s.FontSize(10), s.FontWeight(600), s.TextColor(pal.Muted), s.NoWrap(true))
									})
							}
						})

					// Zoom segmented control: [- | 100% | + | 适应]
					ui.Row().
						Key("sidecar-image-zoom-controls").
						Style(s.Padding(2, 2), s.Gap(2), s.Radius(7), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.NoShrink(true)).
						Children(func() {
							zoomOutBtn := imageZoomSegBtn(pal, "zoom-out", "", "缩小", "缩小 (-25%)", false)
							zoomOutBtn.OnClick(func() {
								_, curZoom, _ := p.ensureImageViewDefaults(filePath)
								next := curZoom - sidecarImageZoomStep
								if next < sidecarMinImageZoom {
									next = sidecarMinImageZoom
								}
								p.imageZoomMap[filePath] = next
								p.imageFitMap[filePath] = false
								p.localRev().Bump()
							})

							pctLabel := fmt.Sprintf("%d%%", int(math.Round(float64(zoom)*100)))
							pctBtn := imageZoomSegBtn(pal, "", pctLabel, "重置缩放", "切换到 100% 原始尺寸", !fit && math.Abs(float64(zoom-1.0)) < 0.01)
							pctBtn.OnClick(func() {
								p.imageZoomMap[filePath] = 1.0
								p.imageFitMap[filePath] = false
								p.localRev().Bump()
							})

							zoomInBtn := imageZoomSegBtn(pal, "zoom-in", "", "放大", "放大 (+25%)", false)
							zoomInBtn.OnClick(func() {
								_, curZoom, _ := p.ensureImageViewDefaults(filePath)
								next := curZoom + sidecarImageZoomStep
								if next > sidecarMaxImageZoom {
									next = sidecarMaxImageZoom
								}
								p.imageZoomMap[filePath] = next
								p.imageFitMap[filePath] = false
								p.localRev().Bump()
							})

							fitBtn := imageZoomSegBtn(pal, "", "适应", "适应", "适应画布大小 (Ctrl+0)", fit)
							fitBtn.OnClick(func() {
								p.imageFitMap[filePath] = true
								p.imageZoomMap[filePath] = 1.0
								p.localRev().Bump()
							})
						})

					// Rotate 90° CCW / CW controls
					if entry != nil && entry.bmp != nil {
						rotLBtn := iconKeycapSized(pal, "arrow-left", "向左旋转", "逆时针旋转 90°", rotDeg != 0, 24)
						rotLBtn.OnClick(func() {
							_, _, curRot := p.ensureImageViewDefaults(filePath)
							p.imageRotMap[filePath] = normalizeRotDeg(curRot - 90)
							p.localRev().Bump()
						})
						rotRBtn := iconKeycapSized(pal, "refresh", "向右旋转", "顺时针旋转 90° (Ctrl+Shift+R)", false, 24)
						rotRBtn.OnClick(func() {
							_, _, curRot := p.ensureImageViewDefaults(filePath)
							p.imageRotMap[filePath] = normalizeRotDeg(curRot + 90)
							p.localRev().Bump()
						})
					}

					// Fullscreen Lightbox trigger
					if entry != nil && entry.bmp != nil {
						lbBtn := iconKeycapSized(pal, "maximize", "弹窗放大", "在灯箱中全屏查看", false, 24)
						lbBtn.OnClick(func() {
							p.openImageLightbox(filePath, fullPath, entry)
						})
					}

					// Quote image to Chat Composer
					quoteBtn := iconKeycapSized(pal, "at-sign", "引用到对话", "将图片路径引用到对话输入框", false, 24)
					quoteBtn.OnClick(func() {
						p.quoteFilePathToComposer(snap, fullPath)
					})

					// Locate in File Tree
					locateBtn := iconKeycapSized(pal, "folder", "在文件树中定位", "在文件树中定位", false, 24)
					locateBtn.OnClick(func() {
						p.revealFileInTree(snap, filePath)
					})

					// Reload image
					reloadBtn := iconKeycapSized(pal, "refresh", "重新加载", "重新读取图片", false, 24)
					reloadBtn.OnClick(func() {
						p.mu.Lock()
						delete(p.imageCache, filePath)
						delete(p.imageRequested, filePath)
						p.mu.Unlock()
						p.fetchImageFile(snap, filePath)
					})

					// Download / Save As
					if entry != nil && len(entry.rawBytes) > 0 {
						dlBtn := iconKeycapSized(pal, "download", "下载图片", "下载 / 另存为图片到本地", false, 24)
						dlBtn.OnClick(func() {
							p.downloadImageEntry(filePath, entry.rawBytes)
						})
					}

					// Copy full path
					copyBtn := iconKeycapSized(pal, "copy", "复制路径", "复制图片完整路径", false, 24)
					copyBtn.OnClick(func() {
						writeClipboard(c, fullPath)
						p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
					})

					// Open in OS default viewer
					openBtn := iconKeycapSized(pal, "external-link", "打开", "使用系统默认程序打开", false, 24)
					openBtn.OnClick(func() {
						p.openInDefaultAppForSnap(snap, fullPath)
					})

					// More image operations overflow menu
					moreImgBtn := iconKeycapSized(pal, "more-horizontal", "更多图片操作", "更多图片操作", false, 24)
					moreImgBtn.PopoverMenuButton(func(m *ui.Menu) {
						m.Item("作为附件添加到对话").OnClick(func() {
							p.attachFileToComposer(snap, filePath)
						})
						m.Item("复制文件 (剪贴板)").OnClick(func() {
							p.stageCopyFilesToClipboard(snap, []string{fullPath}, c)
						})
						if snap.connectionID == "" || snap.connectionID == "local" {
							m.Item("在文件管理器中显示").OnClick(func() {
								p.revealInExplorer(snap, fullPath)
							})
						}
						m.Item("复制相对路径").OnClick(func() {
							rel := displayRelPath(snap.workspace, fullPath)
							if rel == "" {
								rel = fullPath
							}
							writeClipboard(c, rel)
							p.store.PushToast("已复制相对路径", state.ToastSuccess, 2*time.Second)
						})
						if rotDeg != 0 || !fit {
							m.Separator()
							m.Item("重置缩放与旋转").OnClick(func() {
								p.imageFitMap[filePath] = true
								p.imageZoomMap[filePath] = 1.0
								p.imageRotMap[filePath] = 0
								p.localRev().Bump()
							})
						}
					}, sidecarPopoverMenuButtonOptions(pal))
				})
		})

		// 2. Persistent Checkered / Neutral Image Canvas Stage (keeps focus stable across zoom/rotate)
		stage := ui.Box().
			Key("sidecar-image-stage-"+filePath).
			Focusable().
			Label("图片画布 "+pathBase(filePath)).
			Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip))

		stageSize := stage.Size()

		ui.Effect(func() {
			_ = p.store.DarkSig().Get()
			stage.Repaint()
		})

		// Paint crisp subtle transparency checkerboard background.
		stage.Draw(func(painter *ui.Painter, r ui.Rect) {
			paintCheckeredCanvas(painter, r, p.store.DarkSig().Peek())
		})

		stage.Children(func() {
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				_ = p.store.ActiveSessionSig().Get()
				sc := p.trackedSidecar()
				sz := stageSize.Get()
				p.localRev().Track()

				snap := p.snapshot()
				fullPath := resolveFullPath(snap.workspace, filePath)

				p.mu.Lock()
				entry := p.imageCache[filePath]
				loading := p.imageLoadingMap[filePath]
				p.mu.Unlock()

				fit, zoom, rotDeg := p.ensureImageViewDefaults(filePath)
				stageW := sz.Width
				stageH := sz.Height
				if stageW <= 0 {
					w := sc.Width
					if w <= 0 {
						w = theme.SidecarDefaultWidth
					}
					stageW = max(240, w-16)
				}
				if stageH <= 0 {
					stageH = 520
				}

				switch {
				case loading && (entry == nil || entry.bmp == nil):
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
						theme.LiveSpinner(pal, 22)
						ui.Text("正在加载图片…").Style(s.FontSize(12.5), s.TextColor(pal.Muted))
					})

				case entry != nil && entry.errMsg != "":
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24, 20), s.Gap(10)).Children(func() {
						if svg := theme.Icon("alert-triangle"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(26), s.TextColor(pal.Red))
						}
						ui.Text(entry.errMsg).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Ink))
						retryBtn := compactKeycap(pal, "refresh", "重试", "重新读取图片", true)
						retryBtn.OnClick(func() {
							p.mu.Lock()
							delete(p.imageCache, filePath)
							delete(p.imageRequested, filePath)
							p.mu.Unlock()
							p.fetchImageFile(snap, filePath)
						})
					})

				case entry != nil && entry.bmp != nil:
					renderBmp, rw, rh, cssFallback, _ := p.rotatedBitmapOrScheduleAsync(entry, rotDeg)
					if renderBmp == nil {
						renderBmp = entry.bmp
					}
					natW := float32(rw)
					natH := float32(rh)
					if natW <= 0 {
						natW = 320
					}
					if natH <= 0 {
						natH = 240
					}

					if fit {
						availW := max(120, stageW-36)
						availH := max(120, stageH-36)
						drawW, drawH := fitImageDimensions(natW, natH, availW, availH)

						ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(18)).Children(func() {
							frameAttrs := []s.Attr{
								s.Width(drawW), s.Height(drawH), s.Radius(8),
								s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border),
								s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: -4, Color: s.RGBA(15, 23, 42, 0.14)}),
								s.Overflow(s.Clip), s.Cursor(s.CursorPointer),
							}
							if cssFallback && rotDeg != 0 {
								frameAttrs = append(frameAttrs, s.Rotate(float32(rotDeg)))
							}
							frame := ui.Box().
								Key("sidecar-image-frame-" + filePath).
								Style(frameAttrs...).
								Tooltip("点击在灯箱中全屏查看").
								Label("图片预览 " + pathBase(filePath))
							frame.Children(func() {
								ui.Image(renderBmp).Fit(ui.Contain).Style(s.Width(drawW), s.Height(drawH))
							})
							frame.OnClick(func() {
								p.openImageLightbox(filePath, fullPath, entry)
							})
						})
					} else {
						drawW := max(24, natW*zoom)
						drawH := max(24, natH*zoom)

						ui.ScrollView().Key("sidecar-image-scroll-"+filePath).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
							ui.Column().
								Style(s.MinWidth(max(stageW, drawW+36)), s.MinHeight(max(stageH, drawH+36)), s.Align(s.Center), s.Justify(s.Center), s.Padding(18)).
								Children(func() {
									frameAttrs := []s.Attr{
										s.Width(drawW), s.Height(drawH), s.Radius(6),
										s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border),
										s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: -4, Color: s.RGBA(15, 23, 42, 0.14)}),
										s.Overflow(s.Clip), s.Cursor(s.CursorPointer),
									}
									if cssFallback && rotDeg != 0 {
										frameAttrs = append(frameAttrs, s.Rotate(float32(rotDeg)))
									}
									frame := ui.Box().
										Key("sidecar-image-zoomed-frame-" + filePath).
										Style(frameAttrs...).
										Tooltip("点击在灯箱中全屏查看").
										Label("图片预览 " + pathBase(filePath))
									frame.Children(func() {
										ui.Image(renderBmp).Fit(ui.Contain).Style(s.Width(drawW), s.Height(drawH))
									})
									frame.OnClick(func() {
										p.openImageLightbox(filePath, fullPath, entry)
									})
								})
						})
					}

				default:
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
						theme.LiveSpinner(pal, 20)
						ui.Text("准备加载图片…").Style(s.FontSize(12.5), s.TextColor(pal.Muted))
					})
				}
			})
		})

		// 3. Compact 24px Image Metadata Status Footer (reactive)
		ui.Dynamic(func() {
			pal := theme.For(p.store.DarkSig().Get())
			p.localRev().Track()

			p.mu.Lock()
			entry := p.imageCache[filePath]
			p.mu.Unlock()
			fit, zoom, rotDeg := p.ensureImageViewDefaults(filePath)

			ui.Row().
				Key("sidecar-image-footer").
				Style(s.Height(24), s.Width(s.Fill), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Background(pal.SidebarBg), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					ui.Text(imageFormatLabel(filePath)).
						Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(650), s.TextColor(pal.Muted), s.NoWrap(true))
					if entry != nil && entry.bmp != nil {
						ui.Textf("%d × %d px", entry.width, entry.height).
							Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.NoWrap(true))
						ui.Text(formatImageByteSize(entry.byteSize)).
							Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.NoWrap(true))
					}
					ui.Box().Style(s.Grow(1))
					if rotDeg != 0 {
						ui.Textf("旋转 %d°", rotDeg).
							Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.Orange), s.NoWrap(true))
					}
					zoomText := "适应窗口"
					if !fit {
						zoomText = fmt.Sprintf("缩放 %d%%", int(math.Round(float64(zoom)*100)))
					}
					ui.Text(zoomText).
						Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Muted), s.NoWrap(true))
				})
		})
	})
}

func (p *Panel) downloadImageEntry(filePath string, rawBytes []byte) {
	if len(rawBytes) == 0 {
		return
	}
	saveFn := p.saveDownloadFileFn
	if saveFn == nil {
		saveFn = defaultSaveDownloadFile
	}
	name := pathBase(filePath)
	if name == "" {
		name = "image.png"
	}
	dataCopy := append([]byte(nil), rawBytes...)
	go func() {
		saved, savedPath, err := saveFn("保存图片", name, dataCopy)
		if err != nil {
			p.store.PushToast("保存图片失败: "+err.Error(), state.ToastError, 3200*time.Millisecond)
		} else if saved {
			p.store.PushToast("已保存图片: "+pathBase(savedPath), state.ToastSuccess, 2500*time.Millisecond)
		}
		p.localRev().Notify()
	}()
}

func imageZoomSegBtn(pal theme.Palette, iconName, text, label, tooltip string, active bool) ui.Element {
	col := pal.Muted
	weight := 500
	attrs := []s.Attr{
		s.Height(20), s.Padding(0, 6), s.Gap(3),
		s.Align(s.Center), s.Justify(s.Center), s.Radius(5),
		s.Cursor(s.CursorPointer), s.NoShrink(true),
	}
	if active {
		attrs = append(attrs, s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong))
		col = pal.Ink
		weight = 650
	} else {
		attrs = append(attrs, s.Hover(s.Background(pal.CardHover)))
	}
	btn := ui.Row().
		Style(attrs...).
		Role(ui.RoleButton).
		Label(label)

	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(s.FontSize(11.5), s.TextColor(col))
			}
		}
		if text != "" {
			ui.Text(text).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(s.Weight(weight)), s.TextColor(col), s.NoWrap(true))
		}
	})
	return btn
}

func paintCheckeredCanvas(painter *ui.Painter, r ui.Rect, dark bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	bgA := s.Hex("#F4F5F7")
	bgB := s.Hex("#EAEDF1")
	if dark {
		bgA = s.Hex("#16181D")
		bgB = s.Hex("#1C1F26")
	}
	painter.Fill(r, bgA, 0)
	const tile = float32(14)
	cols := int(math.Ceil(float64(r.W / tile)))
	rows := int(math.Ceil(float64(r.H / tile)))
	// Cap excessive iterations on ultra-large virtual bounds.
	if cols > 180 {
		cols = 180
	}
	if rows > 180 {
		rows = 180
	}
	for row := 0; row < rows; row++ {
		y := r.Y + float32(row)*tile
		h := min(tile, r.Y+r.H-y)
		if h <= 0 {
			break
		}
		startCol := row & 1
		for col := startCol; col < cols; col += 2 {
			x := r.X + float32(col)*tile
			w := min(tile, r.X+r.W-x)
			if w <= 0 {
				break
			}
			painter.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, bgB, 0)
		}
	}
}

func fitImageDimensions(imgW, imgH, availW, availH float32) (float32, float32) {
	if imgW <= 0 || imgH <= 0 {
		return min(availW, 420), min(availH, 300)
	}
	scale := min(availW/imgW, availH/imgH)
	if scale > 1.0 {
		scale = 1.0
	}
	if scale <= 0 {
		scale = 1.0
	}
	return max(24, imgW*scale), max(24, imgH*scale)
}

func formatImageByteSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.0f KB", math.Round(float64(n)/1024.0))
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
	}
}
