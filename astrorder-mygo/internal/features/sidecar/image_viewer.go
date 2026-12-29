package sidecar

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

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
	rotatedBmps map[int]*ui.Bitmap
	rotatedDims map[int][2]int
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

func rotateRGBA90CW(src image.Image, steps int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	steps = ((steps % 4) + 4) % 4
	switch steps {
	case 1: // 90 deg CW
		dst := image.NewRGBA(image.Rect(0, 0, sh, sw))
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				dst.Set(sh-1-y, x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	case 2: // 180 deg
		dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				dst.Set(sw-1-x, sh-1-y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	case 3: // 270 deg CW (90 CCW)
		dst := image.NewRGBA(image.Rect(0, 0, sh, sw))
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				dst.Set(y, sw-1-x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	default:
		dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				dst.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	}
}

// rotatedBitmapForEntry returns a rotated *ui.Bitmap and its exact pixel dimensions
// for deg in {0, 90, 180, 270}. If raw bytes cannot be decoded by stdlib image.Decode
// (e.g. WebP/BMP), returns the original bitmap with cssFallback=true so the caller applies Element.Rotate.
func rotatedBitmapForEntry(entry *sidecarImageEntry, deg int) (bmp *ui.Bitmap, w, h int, cssFallback bool) {
	if entry == nil || entry.bmp == nil {
		return nil, 0, 0, false
	}
	deg = normalizeRotDeg(deg)
	if deg == 0 {
		return entry.bmp, entry.width, entry.height, false
	}
	if entry.rotatedBmps != nil {
		if cached, ok := entry.rotatedBmps[deg]; ok && cached != nil {
			dims := entry.rotatedDims[deg]
			return cached, dims[0], dims[1], false
		}
	}
	srcImg, _, err := image.Decode(bytes.NewReader(entry.rawBytes))
	if err != nil {
		return entry.bmp, entry.width, entry.height, true
	}
	rotImg := rotateRGBA90CW(srcImg, deg/90)
	var buf bytes.Buffer
	if encErr := png.Encode(&buf, rotImg); encErr != nil {
		return entry.bmp, entry.width, entry.height, true
	}
	rotBmp, decErr := ui.DecodeBitmap(buf.Bytes())
	if decErr != nil || rotBmp == nil {
		return entry.bmp, entry.width, entry.height, true
	}
	rw, rh := rotImg.Bounds().Dx(), rotImg.Bounds().Dy()
	if entry.rotatedBmps == nil {
		entry.rotatedBmps = make(map[int]*ui.Bitmap)
		entry.rotatedDims = make(map[int][2]int)
	}
	entry.rotatedBmps[deg] = rotBmp
	entry.rotatedDims[deg] = [2]int{rw, rh}
	return rotBmp, rw, rh, false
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

func (p *Panel) imageStageHandle(filePath string) *ui.Handle {
	if p.imageStageHandles == nil {
		p.imageStageHandles = make(map[string]*ui.Handle)
	}
	h := p.imageStageHandles[filePath]
	if h == nil {
		h = &ui.Handle{}
		p.imageStageHandles[filePath] = h
	}
	return h
}

func (p *Panel) fetchImageFile(snap panelSnapshot, filePath string, svc ui.Services) {
	fullPath := resolveFullPath(snap.workspace, filePath)
	p.mu.Lock()
	p.imageLoadingMap[filePath] = true
	p.imageRequested[filePath] = true
	p.mu.Unlock()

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
			p.finishImageFetch(filePath, raw, err, svc)
		}()
		return
	}

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		raw, _, err := p.client.ReadFileBytes(ctx, fullPath, snap.sessionID, snap.connectionID, sidecarImageMaxBytes)
		p.finishImageFetch(filePath, raw, err, svc)
	}()
}

func (p *Panel) finishImageFetch(filePath string, raw []byte, err error, svc ui.Services) {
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
	svc.Invalidate()
}

// renderImageViewerTab renders the real native Sidecar Image Viewer (1:1 ImageViewer.tsx):
//   - Crisp 40px header with filename, resolution & byte-size badge ("1440×900 · 142 KB"),
//     zoom controls (-, 100%, +, 适应), Lightbox fullscreen button, locate-in-tree, reload, copy path, open.
//   - Centered neutral/checkered transparency stage with smooth Fit/Zoom rendering.
//   - Clicking the preview image opens full-screen Lightbox (or toggles fit/zoom if unavailable).
func (p *Panel) renderImageViewerTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, filePath string, svc ui.Services) {
	fullPath := resolveFullPath(snap.workspace, filePath)

	p.mu.Lock()
	entry := p.imageCache[filePath]
	loading := p.imageLoadingMap[filePath]
	requested := p.imageRequested[filePath]
	p.mu.Unlock()

	if entry == nil && !loading && !requested {
		p.fetchImageFile(snap, filePath, svc)
		loading = true
	}

	// Keep legacy single-file pointer aligned for external inspection helpers.
	p.codePath = filePath
	p.codeBinary = false
	p.codeState = nil

	if _, ok := p.imageFitMap[filePath]; !ok {
		p.imageFitMap[filePath] = true
	}
	fit := p.imageFitMap[filePath]
	zoom := p.imageZoomMap[filePath]
	if zoom <= 0 {
		zoom = 1.0
		p.imageZoomMap[filePath] = zoom
	}
	rotDeg := normalizeRotDeg(p.imageRotMap[filePath])

	// Keyboard shortcuts inside Image Viewer: Cmd/Ctrl +/= zoom in, - zoom out, 0 fit, R rotate CW.
	if c.Shortcut(ui.Cmd, ui.KeyEqual) && !c.ShortcutRepeated() {
		next := zoom + sidecarImageZoomStep
		if next > sidecarMaxImageZoom {
			next = sidecarMaxImageZoom
		}
		p.imageZoomMap[filePath] = next
		p.imageFitMap[filePath] = false
		zoom = next
		fit = false
	} else if c.Shortcut(ui.Cmd, ui.KeyMinus) && !c.ShortcutRepeated() {
		next := zoom - sidecarImageZoomStep
		if next < sidecarMinImageZoom {
			next = sidecarMinImageZoom
		}
		p.imageZoomMap[filePath] = next
		p.imageFitMap[filePath] = false
		zoom = next
		fit = false
	} else if c.Shortcut(ui.Cmd, ui.Key0) && !c.ShortcutRepeated() {
		p.imageFitMap[filePath] = true
		p.imageZoomMap[filePath] = 1.0
		fit = true
		zoom = 1.0
	} else if c.Shortcut(0, ui.KeyR) && !c.ShortcutRepeated() {
		rotDeg = normalizeRotDeg(rotDeg + 90)
		p.imageRotMap[filePath] = rotDeg
	}

	metaBadge := ""
	if entry != nil && entry.bmp != nil && entry.width > 0 && entry.height > 0 {
		metaBadge = fmt.Sprintf("%d×%d · %s", entry.width, entry.height, formatImageByteSize(entry.byteSize))
	}

	ui.Column(c).
		Key("sidecar-image-viewer-"+filePath).
		Grow(1).
		FillWidth().
		MinHeight(0).
		Background(pal.CardBg).
		Children(func() {
			// Crisp 40px Image Viewer Toolbar
			ui.Row(c).
				Key("sidecar-image-toolbar").
				Height(40).
				FillWidth().
				Padding(0, 8).
				Gap(4).
				AlignItems(ui.Center).
				Background(pal.CardBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					// Left: icon + filename (cleanly ellipsized when toolbar is narrow) + meta badge.
					ui.Row(c).
						Grow(1).
						MinWidth(0).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							if svg := theme.Icon("image"); svg != nil {
								ui.Icon(c, svg).FontSize(14).TextColor(pal.Violet).Shrink(0)
							}

							ui.Text(c, pathBase(filePath)).
								FontSize(12.5).
								FontWeight(620).
								TextColor(pal.Ink).
								SingleLine().
								Ellipsis("…").
								Shrink(1).
								MinWidth(0).
								Tooltip(fullPath)

							if metaBadge != "" {
								ui.Box(c).
									Key("sidecar-image-meta-badge").
									Padding(1.5, 6).
									Radius(5).
									Background(pal.WellBg).
									Border(1, pal.Border).
									Shrink(0).
									Children(func() {
										ui.Text(c, metaBadge).
											Font("monospace").
											FontSize(10).
											FontWeight(600).
											TextColor(pal.Muted).
											NoWrap()
									})
							}
						})

					// Zoom segmented control: [- | 100% | + | 适应]
					ui.Row(c).
						Key("sidecar-image-zoom-controls").
						Padding(2, 2).
						Gap(2).
						Radius(7).
						Background(pal.WellBg).
						Border(1, pal.Border).
						AlignItems(ui.Center).
						Shrink(0).
						Children(func() {
							zoomOutBtn := imageZoomSegBtn(c, pal, "zoom-out", "", "缩小", "缩小 (-25%)", false)
							if zoomOutBtn.Clicked() {
								next := zoom - sidecarImageZoomStep
								if next < sidecarMinImageZoom {
									next = sidecarMinImageZoom
								}
								p.imageZoomMap[filePath] = next
								p.imageFitMap[filePath] = false
							}

							pctLabel := fmt.Sprintf("%d%%", int(math.Round(float64(zoom)*100)))
							pctBtn := imageZoomSegBtn(c, pal, "", pctLabel, "重置缩放", "切换到 100% 原始尺寸", !fit && math.Abs(float64(zoom-1.0)) < 0.01)
							if pctBtn.Clicked() {
								p.imageZoomMap[filePath] = 1.0
								p.imageFitMap[filePath] = false
							}

							zoomInBtn := imageZoomSegBtn(c, pal, "zoom-in", "", "放大", "放大 (+25%)", false)
							if zoomInBtn.Clicked() {
								next := zoom + sidecarImageZoomStep
								if next > sidecarMaxImageZoom {
									next = sidecarMaxImageZoom
								}
								p.imageZoomMap[filePath] = next
								p.imageFitMap[filePath] = false
							}

							fitBtn := imageZoomSegBtn(c, pal, "", "适应", "适应", "适应画布大小 (Ctrl+0)", fit)
							if fitBtn.Clicked() {
								p.imageFitMap[filePath] = true
								p.imageZoomMap[filePath] = 1.0
							}
						})

					// Rotate 90° CCW / CW controls
					if entry != nil && entry.bmp != nil {
						rotLBtn := iconKeycapSized(c, pal, "arrow-left", "向左旋转", "逆时针旋转 90°", rotDeg != 0, 24)
						if rotLBtn.Clicked() {
							p.imageRotMap[filePath] = normalizeRotDeg(rotDeg - 90)
						}
						rotRBtn := iconKeycapSized(c, pal, "refresh", "向右旋转", "顺时针旋转 90° (R)", false, 24)
						if rotRBtn.Clicked() {
							p.imageRotMap[filePath] = normalizeRotDeg(rotDeg + 90)
						}
					}

					// Fullscreen Lightbox trigger
					if entry != nil && entry.bmp != nil {
						lbBtn := iconKeycapSized(c, pal, "maximize", "弹窗放大", "在灯箱中全屏查看", false, 24)
						if lbBtn.Clicked() {
							p.openImageLightbox(filePath, fullPath, entry)
						}
					}

					// Quote image to Chat Composer
					quoteBtn := iconKeycapSized(c, pal, "at-sign", "引用到对话", "将图片路径引用到对话输入框", false, 24)
					if quoteBtn.Clicked() {
						p.quoteFilePathToComposer(snap, fullPath)
					}

					// Locate in File Tree (expands parent directories automatically)
					locateBtn := iconKeycapSized(c, pal, "folder", "在文件树中定位", "在文件树中定位", false, 24)
					if locateBtn.Clicked() {
						p.revealFileInTree(snap, filePath)
					}

					// Reload image
					reloadBtn := iconKeycapSized(c, pal, "refresh", "重新加载", "重新读取图片", false, 24)
					if reloadBtn.Clicked() {
						p.mu.Lock()
						delete(p.imageCache, filePath)
						delete(p.imageRequested, filePath)
						p.mu.Unlock()
						p.fetchImageFile(snap, filePath, svc)
					}

					// Download / Save As
					if entry != nil && len(entry.rawBytes) > 0 {
						dlBtn := iconKeycapSized(c, pal, "download", "下载图片", "下载 / 另存为图片到本地", false, 24)
						if dlBtn.Clicked() {
							p.downloadImageEntry(filePath, entry.rawBytes, svc)
						}
					}

					// Copy full path
					copyBtn := iconKeycapSized(c, pal, "copy", "复制路径", "复制图片完整路径", false, 24)
					if copyBtn.Clicked() {
						svc.WriteClipboard(fullPath)
						p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
					}

					// Open in OS default viewer
					openBtn := iconKeycapSized(c, pal, "external-link", "打开", "使用系统默认程序打开", false, 24)
					if openBtn.Clicked() {
						p.openInDefaultAppForSnap(snap, fullPath)
					}

					// More image operations overflow menu
					moreImgBtn := iconKeycapSized(c, pal, "more-horizontal", "更多图片操作", "更多图片操作", false, 24)
					moreImgBtn.PopoverMenuButton(func(m *ui.Menu) {
						if m.Item("作为附件添加到对话").Chosen() {
							p.attachFileToComposer(snap, filePath, svc)
						}
						if m.Item("复制文件 (剪贴板)").Chosen() {
							p.stageCopyFilesToClipboard(snap, []string{fullPath}, svc)
						}
						if snap.connectionID == "" || snap.connectionID == "local" {
							if m.Item("在文件管理器中显示").Chosen() {
								p.revealInExplorer(snap, fullPath)
							}
						}
						if m.Item("复制相对路径").Chosen() {
							rel := displayRelPath(snap.workspace, fullPath)
							if rel == "" {
								rel = fullPath
							}
							svc.WriteClipboard(rel)
							p.store.PushToast("已复制相对路径", state.ToastSuccess, 2*time.Second)
						}
						if rotDeg != 0 || !fit {
							m.Separator()
							if m.Item("重置缩放与旋转").Chosen() {
								p.imageFitMap[filePath] = true
								p.imageZoomMap[filePath] = 1.0
								p.imageRotMap[filePath] = 0
							}
						}
					}, sidecarPopoverMenuButtonOptions(pal))
				})

			// Checkered / Neutral Image Canvas Stage
			stageHandle := p.imageStageHandle(filePath)
			stage := ui.Box(c).
				Key("sidecar-image-stage-"+filePath).
				Bind(stageHandle).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Clip()

			// Paint crisp subtle transparency checkerboard background.
			stage.Draw(func(painter *ui.Painter, r ui.Rect) {
				paintCheckeredCanvas(painter, r, pal.Dark)
			})

			stageBounds := stageHandle.Bounds(c)
			stageW := stageBounds.W
			stageH := stageBounds.H
			if stageW <= 0 {
				stageW = max(240, snap.width-16)
			}
			if stageH <= 0 {
				stageH = 520
			}

			stage.Children(func() {
				switch {
				case loading && (entry == nil || entry.bmp == nil):
					ui.Column(c).Fill().Center().Gap(10).Children(func() {
						theme.LiveSpinner(c, pal, 22)
						ui.Text(c, "正在加载图片…").FontSize(12.5).TextColor(pal.Muted)
					})

				case entry != nil && entry.errMsg != "":
					ui.Column(c).Fill().Center().Padding(24, 20).Gap(10).Children(func() {
						if svg := theme.Icon("alert-triangle"); svg != nil {
							ui.Icon(c, svg).FontSize(26).TextColor(pal.Red)
						}
						ui.Text(c, entry.errMsg).FontSize(13).FontWeight(600).TextColor(pal.Ink).Wrap()
						retryBtn := compactKeycap(c, pal, "refresh", "重试", "重新读取图片", true)
						if retryBtn.Clicked() {
							p.mu.Lock()
							delete(p.imageCache, filePath)
							delete(p.imageRequested, filePath)
							p.mu.Unlock()
							p.fetchImageFile(snap, filePath, svc)
						}
					})

				case entry != nil && entry.bmp != nil:
					renderBmp, rw, rh, cssFallback := rotatedBitmapForEntry(entry, rotDeg)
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

						ui.Column(c).Fill().Center().Padding(18).Children(func() {
							frame := ui.Box(c).
								Key("sidecar-image-frame-"+filePath).
								Size(drawW, drawH).
								Radius(8).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Shadow(0, 6, 20, -4, ui.RGBA(15, 23, 42, 0.14)).
								Clip().
								Cursor(ui.CursorPointer).
								Tooltip("点击在灯箱中全屏查看").
								Label("图片预览 " + pathBase(filePath))
							if cssFallback && rotDeg != 0 {
								frame.Rotate(float32(rotDeg))
							}
							frame.Children(func() {
								ui.Image(c, renderBmp).Size(drawW, drawH).Fit(ui.Contain)
							})
							if frame.Clicked() {
								p.openImageLightbox(filePath, fullPath, entry)
							}
						})
					} else {
						drawW := max(24, natW*zoom)
						drawH := max(24, natH*zoom)

						ui.Scroll(c).Key("sidecar-image-scroll-"+filePath).Fill().Children(func() {
							ui.Column(c).
								MinWidth(max(stageW, drawW+36)).
								MinHeight(max(stageH, drawH+36)).
								Center().
								Padding(18).
								Children(func() {
									frame := ui.Box(c).
										Key("sidecar-image-zoomed-frame-"+filePath).
										Size(drawW, drawH).
										Radius(6).
										Background(pal.CardBg).
										Border(1, pal.Border).
										Shadow(0, 6, 20, -4, ui.RGBA(15, 23, 42, 0.14)).
										Clip().
										Cursor(ui.CursorPointer).
										Tooltip("点击在灯箱中全屏查看").
										Label("图片预览 " + pathBase(filePath))
									if cssFallback && rotDeg != 0 {
										frame.Rotate(float32(rotDeg))
									}
									frame.Children(func() {
										ui.Image(c, renderBmp).Size(drawW, drawH).Fit(ui.Contain)
									})
									if frame.Clicked() {
										p.openImageLightbox(filePath, fullPath, entry)
									}
								})
						})
					}

				default:
					ui.Column(c).Fill().Center().Gap(8).Children(func() {
						theme.LiveSpinner(c, pal, 20)
						ui.Text(c, "准备加载图片…").FontSize(12.5).TextColor(pal.Muted)
					})
				}
			})

			// Compact 24px Image Metadata Status Footer
			ui.Row(c).
				Key("sidecar-image-footer").
				Height(24).
				FillWidth().
				Padding(0, 10).
				Gap(10).
				AlignItems(ui.Center).
				Background(pal.SidebarBg).
				BorderWidth(1, 0, 0, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					ui.Text(c, imageFormatLabel(filePath)).
						Font("monospace").
						FontSize(10.5).
						FontWeight(650).
						TextColor(pal.Muted).
						NoWrap()
					if entry != nil && entry.bmp != nil {
						ui.Text(c, fmt.Sprintf("%d × %d px", entry.width, entry.height)).
							Font("monospace").
							FontSize(10.5).
							TextColor(pal.Subtle).
							NoWrap()
						ui.Text(c, formatImageByteSize(entry.byteSize)).
							Font("monospace").
							FontSize(10.5).
							TextColor(pal.Subtle).
							NoWrap()
					}
					ui.Box(c).Grow(1)
					if rotDeg != 0 {
						ui.Text(c, fmt.Sprintf("旋转 %d°", rotDeg)).
							Font("monospace").
							FontSize(10.5).
							FontWeight(600).
							TextColor(pal.Orange).
							NoWrap()
					}
					zoomText := "适应窗口"
					if !fit {
						zoomText = fmt.Sprintf("缩放 %d%%", int(math.Round(float64(zoom)*100)))
					}
					ui.Text(c, zoomText).
						Font("monospace").
						FontSize(10.5).
						TextColor(pal.Muted).
						NoWrap()
				})
		})
}

func (p *Panel) downloadImageEntry(filePath string, rawBytes []byte, svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func imageZoomSegBtn(c *ui.Context, pal theme.Palette, iconName, text, label, tooltip string, active bool) ui.Element {
	btn := ui.Row(c).
		Height(20).
		Padding(0, 6).
		Gap(3).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Radius(5).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(label).
		Shrink(0)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	col := pal.Muted
	weight := 500
	if active {
		btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
		col = pal.Ink
		weight = 650
	} else if btn.Hovered() {
		btn.Background(pal.CardHover)
		col = pal.Ink
	}
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(c, svg).FontSize(11.5).TextColor(col)
			}
		}
		if text != "" {
			ui.Text(c, text).Font("monospace").FontSize(10.5).FontWeight(weight).TextColor(col).NoWrap()
		}
	})
	return btn
}

func paintCheckeredCanvas(painter *ui.Painter, r ui.Rect, dark bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	bgA := ui.Hex("#F4F5F7")
	bgB := ui.Hex("#EAEDF1")
	if dark {
		bgA = ui.Hex("#16181D")
		bgB = ui.Hex("#1C1F26")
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
