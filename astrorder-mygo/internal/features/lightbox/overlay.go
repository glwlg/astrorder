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
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	maxCachedImages      = 24
	maxLightboxTempFiles = 16
	zoomStep             = float32(0.25)
	minZoom              = float32(0.5)
	maxZoom              = float32(4.0)
	topBarHeight         = float32(52)
	narrowBreakWidth     = float32(520)
	narrowBottomBarH     = float32(50)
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
	rev    *state.LocalRev

	// Platform action hooks (default to mygo.Shell / mygo.Share / mygo.Clipboard; overridable in unit tests).
	openExternalFn  func(url string, c *ui.Context) error
	openLocalFileFn func(localPath, filename string, rawBytes []byte, c *ui.Context) error
	copyImageFn     func(pngBytes []byte, c *ui.Context) error

	mu         sync.Mutex
	cache      map[string]*cachedImage
	cacheOrder []string
}

// New constructs a Lightbox Overlay bound to store and client.
func New(store *state.Store, client *api.Client) *Overlay {
	return &Overlay{
		store:           store,
		client:          client,
		rev:             state.NewLocalRev(),
		openExternalFn:  defaultOpenExternal,
		openLocalFileFn: defaultOpenLocalImage,
		copyImageFn:     defaultCopyImage,
		cache:           make(map[string]*cachedImage),
	}
}

func (o *Overlay) localRev() *state.LocalRev {
	o.mu.Lock()
	if o.rev == nil {
		o.rev = state.NewLocalRev()
	}
	r := o.rev
	o.mu.Unlock()
	return r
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

func (o *Overlay) currentImageAndEntry() (lightboxSnapshot, state.LightboxImage, *cachedImage) {
	snap := o.snapshot()
	if !snap.open || len(snap.images) == 0 {
		return snap, state.LightboxImage{}, nil
	}
	cur := snap.images[snap.index]
	entry := o.ensureImage(cur)
	return snap, cur, entry
}

type stageKey struct {
	imageKey string
	title    string
	status   imageLoadStatus
	errMsg   string
	width    float32
	height   float32
}

type captionKey struct {
	caption string
	dims    string
}

// View renders the full-viewport ui.Overlay modal when store.Lightbox.Open is true.
// Renders nothing (0px layout shift) while closed.
func (o *Overlay) View() {
	c := ui.Current()
	if o == nil || o.store == nil {
		return
	}
	rev := o.localRev()
	o.store.BindUIContext(c)
	rev.BindUIContext(c)

	isOpen := ui.NewMemo(func() bool {
		_ = o.store.OverlaySig().Get()
		snap := o.snapshot()
		return snap.open && len(snap.images) > 0
	})

	ui.Show(isOpen, func() {
		ui.Overlay(func() {
			o.renderOpen(c, rev)
		})
	})
}

func (o *Overlay) renderOpen(c *ui.Context, rev *state.LocalRev) {
	backdrop := ui.Box().
		Key("lightbox-backdrop").
		Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Top(0),
			style.Right(0),
			style.Bottom(0),
			style.Background(func() style.Color {
				return theme.For(o.store.DarkSig().Get()).OverlayBackdrop
			}),
		).
		Modal().
		Role(ui.RoleDialog).
		Label("图片灯箱预览")

	// Wheel & pinch zoom directly on the viewport.
	backdrop.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.DY == 0 {
			return false
		}
		delta := zoomStep
		if ev.DY > 0 {
			delta = -zoomStep
		}
		o.store.LightboxZoom(delta)
		return true
	})
	backdrop.OnPinch(func(p ui.Pinch) {
		if p.Scale > 0 && p.Scale != 1 {
			snap := o.snapshot()
			o.setZoom(snap.zoom * p.Scale)
		}
	})

	// Global overlay keyboard navigation while open.
	backdrop.
		OverlayShortcut(0, ui.KeyEscape, func() {
			o.store.CloseLightbox()
		}).
		OverlayShortcut(0, ui.KeyBack, func() {
			o.store.CloseLightbox()
		}).
		OverlayShortcut(0, ui.KeyLeft, func() {
			if len(o.snapshot().images) > 1 {
				o.store.LightboxStep(-1)
			}
		}).
		OverlayShortcut(0, ui.KeyRight, func() {
			if len(o.snapshot().images) > 1 {
				o.store.LightboxStep(1)
			}
		}).
		OverlayShortcut(0, ui.KeyEqual, func() {
			o.store.LightboxZoom(zoomStep)
		}).
		OverlayShortcut(ui.Shift, ui.KeyEqual, func() {
			o.store.LightboxZoom(zoomStep)
		}).
		OverlayShortcut(0, ui.KeyMinus, func() {
			o.store.LightboxZoom(-zoomStep)
		}).
		OverlayShortcut(0, ui.Key0, func() {
			o.resetView()
		})

	// Clicking empty backdrop closes the Lightbox cleanly.
	backdrop.OnClick(func() {
		o.store.CloseLightbox()
	})

	hasMultiple := ui.NewMemo(func() bool {
		_ = o.store.OverlaySig().Get()
		return len(o.snapshot().images) > 1
	})

	isNarrow := ui.NewMemo(func() bool {
		if c == nil {
			return false
		}
		w := c.Size().Get().Width
		return w > 0 && w < narrowBreakWidth
	})

	backdrop.Children(func() {
		// Main centered image viewport (behind floating top bar & gallery arrows).
		o.renderStage(c, rev, isNarrow)

		// Floating gallery prev/next arrows when multiple images exist.
		ui.Show(hasMultiple, func() {
			o.renderGalleryArrows(c, isNarrow)
		})

		// Floating top translucent control bar (safe-area aware; compact on <520px).
		o.renderTopBar(c, isNarrow)

		// Compact bottom action toolbar for narrow / mobile viewports (<520px).
		ui.Show(isNarrow, func() {
			o.renderNarrowBottomBar(c)
		})

		// Optional bottom caption & image dimensions pill (safe-area aware).
		o.renderBottomCaption(c, rev, isNarrow)
	})
}

func lightboxSafeArea(c *ui.Context) ui.Insets {
	if c == nil {
		return ui.Insets{}
	}
	return c.SafeArea().Get()
}

func (o *Overlay) renderTopBar(c *ui.Context, isNarrow *ui.Memo[bool]) {
	barBg := style.RGBA(18, 20, 25, 0.84)
	barBorder := style.RGBA(255, 255, 255, 0.12)
	fg := style.Hex("#F5F4F0")
	fgMuted := style.Hex("#B8BCC6")

	bar := ui.Row().
		Key("lightbox-topbar").
		Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Top(0),
			style.Right(0),
			style.Height(func() float32 {
				sa := lightboxSafeArea(c)
				return sa.Top + topBarHeight
			}),
			style.Padding(func() style.Edges {
				sa := lightboxSafeArea(c)
				hPad := float32(14)
				if isNarrow.Get() {
					hPad = 10
				}
				return style.Pad(sa.Top, max(hPad, sa.Right+8), 0, max(hPad, sa.Left+8))
			}),
			style.Gap(func() float32 {
				if isNarrow.Get() {
					return 6
				}
				return 10
			}),
			style.Align(style.Center),
			style.Background(barBg),
			style.BorderColor(barBorder),
			style.BorderWidth(0, 0, 1, 0),
		)

	// Absorb clicks on the top bar so they don't bubble to backdrop close.
	bar.OnClick(func() {})

	hasOpenTarget := ui.NewMemo(func() bool {
		_ = o.store.OverlaySig().Get()
		snap := o.snapshot()
		if len(snap.images) == 0 {
			return false
		}
		cur := snap.images[snap.index]
		return strings.TrimSpace(cur.URL) != "" || len(cur.Bytes) > 0
	})

	isWide := ui.NewMemo(func() bool {
		return !isNarrow.Get()
	})

	bar.Children(func() {
		// Left: image icon + title + gallery counter (e.g. "1 / 3").
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			if svg := theme.Icon("image"); svg != nil {
				ui.Icon(svg).Style(
					style.FontSize(15),
					style.NoShrink(true),
					style.TextColor(func() style.Color {
						return theme.For(o.store.DarkSig().Get()).Orange
					}),
				)
			}
			ui.Text(func() string {
				_ = o.store.OverlaySig().Get()
				snap := o.snapshot()
				if len(snap.images) == 0 {
					return "图片预览"
				}
				return imageTitle(snap.images[snap.index])
			}).
				Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(fg), style.NoWrap(true), style.Shrink(1), style.MinWidth(0)).
				TruncateMiddle()

			// Gallery counter badge.
			ui.Box().
				Key("lightbox-counter").
				Style(style.Padding(2, 8), style.Radius(99), style.Background(style.RGBA(255, 255, 255, 0.12)), style.NoShrink(true)).
				Children(func() {
					ui.Text(func() string {
						_ = o.store.OverlaySig().Get()
						snap := o.snapshot()
						return fmt.Sprintf("%d / %d", snap.index+1, len(snap.images))
					}).
						Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(fgMuted), style.NoWrap(true))
				})
		})

		// Wide / desktop controls remain inline in the top bar; narrow viewports (<520px)
		// move them into the dedicated safe-area bottom toolbar to prevent right-edge overflow.
		ui.Show(isWide, func() {
			// Center/Right: Zoom controls (-, 100%, +, 适应).
			ui.Row().
				Key("lightbox-zoom-controls").
				Style(
					style.Padding(3, 4),
					style.Gap(2),
					style.Align(style.Center),
					style.Radius(8),
					style.Background(style.RGBA(255, 255, 255, 0.08)),
					style.BorderWidth(1),
					style.BorderColor(style.RGBA(255, 255, 255, 0.12)),
					style.NoShrink(true),
				).
				Children(func() {
					zoomOutBtn := topBarButton("zoom-out", "", "缩小", "缩小 (-)")
					zoomOutBtn.OnClick(func() {
						o.store.LightboxZoom(-zoomStep)
					})

					pctBtn := topBarButtonDynamic("", func() string {
						_ = o.store.OverlaySig().Get()
						snap := o.snapshot()
						return fmt.Sprintf("%d%%", int(math.Round(float64(snap.zoom)*100)))
					}, "重置缩放", "重置为 100% (0)")
					pctBtn.OnClick(func() {
						o.resetView()
					})

					zoomInBtn := topBarButton("zoom-in", "", "放大", "放大 (+)")
					zoomInBtn.OnClick(func() {
						o.store.LightboxZoom(zoomStep)
					})

					fitBtn := topBarButton("maximize", "适应", "适应", "适应窗口大小 (0)")
					fitBtn.OnClick(func() {
						o.resetView()
					})
				})

			// Copy & Open Original actions.
			copyBtn := topBarButton("copy", "复制", "复制", "复制图片到剪贴板")
			copyBtn.OnClick(func() {
				_, cur, entry := o.currentImageAndEntry()
				o.handleCopy(cur, entry, c)
			})

			ui.Show(hasOpenTarget, func() {
				openBtn := topBarButton("external-link", "打开原图", "打开原图", "查看或保存原图")
				openBtn.OnClick(func() {
					_, cur, entry := o.currentImageAndEntry()
					if cur.URL != "" || len(cur.Bytes) > 0 {
						o.handleOpenOriginal(cur, entry, c)
					}
				})
			})
		})

		// Close button (×) — always visible & reachable on every viewport width.
		closeBtn := topBarButton("x", "", "关闭", "关闭预览 (Esc)",
			style.MinWidth(func() float32 {
				if isNarrow.Get() {
					return 36
				}
				return 28
			}),
			style.Height(func() float32 {
				if isNarrow.Get() {
					return 36
				}
				return 28
			}),
		)
		closeBtn.OnClick(func() {
			o.store.CloseLightbox()
		})
	})
}

func (o *Overlay) renderNarrowBottomBar(c *ui.Context) {
	hasOpenTarget := ui.NewMemo(func() bool {
		_ = o.store.OverlaySig().Get()
		snap := o.snapshot()
		if len(snap.images) == 0 {
			return false
		}
		cur := snap.images[snap.index]
		return strings.TrimSpace(cur.URL) != "" || len(cur.Bytes) > 0
	})

	wrap := ui.Row().
		Key("lightbox-bottom-bar").
		Style(
			style.Position(style.Absolute),
			style.Left(func() float32 {
				sa := lightboxSafeArea(c)
				return max(float32(8), sa.Left+8)
			}),
			style.Right(func() float32 {
				sa := lightboxSafeArea(c)
				return max(float32(8), sa.Right+8)
			}),
			style.Bottom(func() float32 {
				sa := lightboxSafeArea(c)
				return max(float32(10), sa.Bottom+8)
			}),
			style.Justify(style.Center),
		).
		PassThrough(true)

	wrap.Children(func() {
		pill := ui.Row().
			Key("lightbox-bottom-actions").
			Style(
				style.MinHeight(44),
				style.Padding(4, 8),
				style.Gap(4),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Radius(14),
				style.Background(style.RGBA(18, 20, 25, 0.88)),
				style.BorderWidth(1),
				style.BorderColor(style.RGBA(255, 255, 255, 0.14)),
				style.MaxWidth(style.Percent(100)),
			).
			OnClick(func() {})

		pill.Children(func() {
			compactBtnAttrs := []style.Attr{style.Height(36), style.Padding(0, 7)}

			zoomOutBtn := topBarButton("zoom-out", "", "缩小", "缩小 (-)", compactBtnAttrs...)
			zoomOutBtn.OnClick(func() {
				o.store.LightboxZoom(-zoomStep)
			})

			pctBtn := topBarButtonDynamic("", func() string {
				_ = o.store.OverlaySig().Get()
				snap := o.snapshot()
				return fmt.Sprintf("%d%%", int(math.Round(float64(snap.zoom)*100)))
			}, "重置缩放", "重置为 100% (0)", style.Height(36), style.Padding(0, 6))
			pctBtn.OnClick(func() {
				o.resetView()
			})

			zoomInBtn := topBarButton("zoom-in", "", "放大", "放大 (+)", compactBtnAttrs...)
			zoomInBtn.OnClick(func() {
				o.store.LightboxZoom(zoomStep)
			})

			fitBtn := topBarButton("maximize", "", "适应", "适应窗口大小 (0)", compactBtnAttrs...)
			fitBtn.OnClick(func() {
				o.resetView()
			})

			ui.Box().Style(style.Width(1), style.Height(20), style.Background(style.RGBA(255, 255, 255, 0.14)), style.NoShrink(true))

			copyBtn := topBarButton("copy", "复制", "复制", "复制图片到剪贴板", compactBtnAttrs...)
			copyBtn.OnClick(func() {
				_, cur, entry := o.currentImageAndEntry()
				o.handleCopy(cur, entry, c)
			})

			ui.Show(hasOpenTarget, func() {
				openBtn := topBarButton("external-link", "原图", "打开原图", "查看或保存原图", compactBtnAttrs...)
				openBtn.OnClick(func() {
					_, cur, entry := o.currentImageAndEntry()
					if cur.URL != "" || len(cur.Bytes) > 0 {
						o.handleOpenOriginal(cur, entry, c)
					}
				})
			})
		})
	})
}

func topBarButton(iconName, text, label, tooltip string, extra ...style.Attr) ui.Element {
	return buildTopBarButton(iconName, text, nil, label, tooltip, extra...)
}

func topBarButtonDynamic(iconName string, textFn func() string, label, tooltip string, extra ...style.Attr) ui.Element {
	return buildTopBarButton(iconName, "", textFn, label, tooltip, extra...)
}

func buildTopBarButton(iconName, staticText string, textFn func() string, label, tooltip string, extra ...style.Attr) ui.Element {
	attrs := []style.Attr{
		style.Height(28),
		style.Padding(0, 8),
		style.Gap(5),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Radius(6),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
		style.Hover(style.Background(style.RGBA(255, 255, 255, 0.16))),
		style.Pressed(style.Background(style.RGBA(255, 255, 255, 0.24))),
	}
	attrs = append(attrs, extra...)
	btn := ui.Row().
		Style(attrs...).
		Role(ui.RoleButton).
		Label(label)

	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	fg := style.Hex("#F5F4F0")
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(style.FontSize(14), style.TextColor(fg))
			}
		}
		if textFn != nil {
			ui.Text(textFn).Style(style.FontSize(12), style.FontWeight(560), style.TextColor(fg), style.NoWrap(true))
		} else if staticText != "" {
			ui.Text(staticText).Style(style.FontSize(12), style.FontWeight(560), style.TextColor(fg), style.NoWrap(true))
		}
	})
	return btn
}

func (o *Overlay) renderStage(c *ui.Context, rev *state.LocalRev, isNarrow *ui.Memo[bool]) {
	// Stage spans below the safe top bar and above the safe bottom inset; PassThrough allows
	// empty space around the image to click through to the backdrop for click-outside dismiss.
	stage := ui.Box().
		Key("lightbox-stage").
		Style(
			style.Position(style.Absolute),
			style.Left(func() float32 { return lightboxSafeArea(c).Left }),
			style.Top(func() float32 { return lightboxSafeArea(c).Top + topBarHeight }),
			style.Right(func() float32 { return lightboxSafeArea(c).Right }),
			style.Bottom(func() float32 {
				sa := lightboxSafeArea(c)
				if isNarrow.Get() {
					return max(float32(10), sa.Bottom+8) + narrowBottomBarH
				}
				return sa.Bottom
			}),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Overflow(style.Clip),
		).
		PassThrough(true)

	// Only rebuild stage content when the active image identity or load status changes,
	// keeping imgBox intact during zoom and pointer drag pan.
	stageMeta := ui.NewMemo(func() stageKey {
		_ = o.store.OverlaySig().Get()
		_ = rev.Sig().Get()
		snap, cur, entry := o.currentImageAndEntry()
		if !snap.open || len(snap.images) == 0 {
			return stageKey{}
		}
		k := stageKey{
			imageKey: o.cacheKeyFor(cur),
			title:    imageTitle(cur),
		}
		if entry != nil {
			k.status = entry.status
			k.errMsg = entry.errMsg
			k.width = entry.width
			k.height = entry.height
		}
		return k
	})

	stage.Children(func() {
		ui.Dynamic(func() {
			meta := stageMeta.Get()
			if meta.imageKey == "" {
				return
			}
			_, cur, entry := o.currentImageAndEntry()

			switch {
			case entry == nil || entry.status == statusLoading:
				card := ui.Column().
					Style(
						style.Padding(20, 26),
						style.Gap(10),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Radius(12),
						style.Background(style.RGBA(18, 20, 25, 0.82)),
						style.BorderWidth(1),
						style.BorderColor(style.RGBA(255, 255, 255, 0.12)),
					).
					OnClick(func() {})
				card.Children(func() {
					theme.LiveSpinner(theme.For(o.store.DarkSig().Peek()), 24)
					ui.Text("正在加载图片...").Style(style.FontSize(13), style.TextColor(style.Hex("#ECEBE6")))
				})

			case entry.status == statusError || entry.src == nil:
				card := ui.Column().
					Style(
						style.Padding(20, 28),
						style.Gap(10),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Radius(12),
						style.Background(style.RGBA(24, 26, 32, 0.90)),
						style.BorderWidth(1),
						style.BorderColor(style.RGBA(255, 255, 255, 0.14)),
					).
					OnClick(func() {})
				card.Children(func() {
					if svg := theme.Icon("alert-triangle"); svg != nil {
						ui.Icon(svg).Style(
							style.FontSize(24),
							style.TextColor(func() style.Color {
								return theme.For(o.store.DarkSig().Get()).Red
							}),
						)
					}
					errTxt := "图片加载失败"
					if entry != nil && entry.errMsg != "" {
						errTxt = entry.errMsg
					}
					ui.Text(errTxt).Style(style.FontSize(13), style.TextColor(style.Hex("#ECEBE6")))
					retry := topBarButton(
						"refresh",
						"重新加载",
						"重新加载",
						"重试加载当前图片",
						style.Background(style.RGBA(255, 255, 255, 0.12)),
					)
					retry.OnClick(func() {
						o.retryImage(cur)
					})
				})

			default:
				src := entry.src
				imgNaturalW, imgNaturalH := entry.width, entry.height
				sizeReader := c.Size()
				fittedSize := ui.NewMemo(func() ui.Size {
					sz := sizeReader.Get()
					sa := lightboxSafeArea(c)
					narrow := isNarrow.Get()
					winW, winH := sz.Width, sz.Height
					if winW <= 0 {
						winW = 960
					}
					if winH <= 0 {
						winH = 640
					}
					horizReserve := float32(132)
					vertReserve := topBarHeight + 96
					if narrow {
						horizReserve = 24
						vertReserve = topBarHeight + narrowBottomBarH + 56
					}
					availW := max(160, winW-sa.Left-sa.Right-horizReserve)
					availH := max(160, winH-sa.Top-sa.Bottom-vertReserve)
					w, h := fitSize(imgNaturalW, imgNaturalH, availW, availH)
					return ui.Size{Width: w, Height: h}
				})

				draggingSig := ui.NewSignal(false)
				var isDragging bool
				var lastWin ui.Point

				imgBox := ui.Box().
					Key("lightbox-image-frame").
					Style(
						style.Width(func() float32 { return fittedSize.Get().Width }),
						style.Height(func() float32 { return fittedSize.Get().Height }),
						style.Radius(6),
						style.Overflow(style.Clip),
						style.Cursor(func() style.CursorShape {
							if draggingSig.Get() {
								return style.CursorGrabbing
							}
							return style.CursorGrab
						}),
						style.Pose(func() style.Transform {
							_ = o.store.OverlaySig().Get()
							snap := o.snapshot()
							return style.Transform{
								X:     snap.panX,
								Y:     snap.panY,
								Scale: snap.zoom,
							}
						}),
					).
					Label(meta.title)

				imgBox.OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						if ev.Clicks >= 2 {
							isDragging = false
							draggingSig.Set(false)
							if o.snapshot().zoom > 1.05 {
								o.resetView()
							} else {
								o.setZoom(2.0)
							}
							return
						}
						isDragging = true
						lastWin = ev.Window
						draggingSig.Set(true)
					case ui.PointerMove:
						if !isDragging {
							return
						}
						dx := ev.Window.X - lastWin.X
						dy := ev.Window.Y - lastWin.Y
						lastWin = ev.Window
						if dx != 0 || dy != 0 {
							o.store.UpdateDomains(state.DomainOverlay, func(st *state.State) {
								if !st.Lightbox.Open {
									return
								}
								st.Lightbox.PanX += dx
								st.Lightbox.PanY += dy
							})
						}
					case ui.PointerRelease, ui.PointerCancel:
						if isDragging {
							isDragging = false
							draggingSig.Set(false)
						}
					}
				})
				// Absorb clicks on the image so clicking it does not close the backdrop.
				imgBox.OnClick(func() {})

				imgBox.Children(func() {
					ui.Image(func() ui.ImageSource { return src }).
						Fit(ui.Contain).
						Style(
							style.Width(func() float32 { return fittedSize.Get().Width }),
							style.Height(func() float32 { return fittedSize.Get().Height }),
						)
				})
			}
		})
	})
}

func (o *Overlay) renderGalleryArrows(c *ui.Context, isNarrow *ui.Memo[bool]) {
	makeArrow := func(key, iconName, label string, delta int) ui.Element {
		btn := ui.Box().
			Key(key).
			Style(
				style.Width(44),
				style.Height(44),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Radius(22),
				style.Background(style.RGBA(18, 20, 25, 0.72)),
				style.BorderWidth(1),
				style.BorderColor(style.RGBA(255, 255, 255, 0.16)),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(style.LightDark(theme.Light().Orange.Alpha(0.9), theme.Dark().Orange.Alpha(0.9)))),
				style.Pressed(style.Background(theme.ColorOrange)),
			).
			Role(ui.RoleButton).
			Label(label)
		btn.Children(func() {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(style.FontSize(20), style.TextColor(style.Hex("#FFFFFF")))
			}
		})
		btn.OnClick(func() {
			o.store.LightboxStep(delta)
		})
		return btn
	}

	// Left arrow container.
	ui.Box().
		Style(
			style.Position(style.Absolute),
			style.Left(func() float32 {
				sa := lightboxSafeArea(c)
				if isNarrow.Get() {
					return sa.Left + 8
				}
				return sa.Left + 18
			}),
			style.Top(func() float32 { return lightboxSafeArea(c).Top + topBarHeight }),
			style.Bottom(func() float32 {
				sa := lightboxSafeArea(c)
				if isNarrow.Get() {
					return max(float32(10), sa.Bottom+8) + narrowBottomBarH
				}
				return sa.Bottom
			}),
			style.Align(style.Center),
			style.Justify(style.Center),
		).
		PassThrough(true).
		Children(func() {
			makeArrow("lightbox-prev", "chevron-left", "上一张", -1)
		})

	// Right arrow container.
	ui.Box().
		Style(
			style.Position(style.Absolute),
			style.Right(func() float32 {
				sa := lightboxSafeArea(c)
				if isNarrow.Get() {
					return sa.Right + 8
				}
				return sa.Right + 18
			}),
			style.Top(func() float32 { return lightboxSafeArea(c).Top + topBarHeight }),
			style.Bottom(func() float32 {
				sa := lightboxSafeArea(c)
				if isNarrow.Get() {
					return max(float32(10), sa.Bottom+8) + narrowBottomBarH
				}
				return sa.Bottom
			}),
			style.Align(style.Center),
			style.Justify(style.Center),
		).
		PassThrough(true).
		Children(func() {
			makeArrow("lightbox-next", "chevron-right", "下一张", 1)
		})
}

func (o *Overlay) renderBottomCaption(c *ui.Context, rev *state.LocalRev, isNarrow *ui.Memo[bool]) {
	info := ui.NewMemo(func() captionKey {
		_ = o.store.OverlaySig().Get()
		_ = rev.Sig().Get()
		snap, cur, entry := o.currentImageAndEntry()
		if !snap.open || len(snap.images) == 0 {
			return captionKey{}
		}
		var out captionKey
		out.caption = strings.TrimSpace(cur.Caption)
		if entry != nil && entry.status == statusReady && entry.width > 0 && entry.height > 0 {
			out.dims = fmt.Sprintf("%d × %d px", int(entry.width), int(entry.height))
		}
		return out
	})

	ui.Dynamic(func() {
		ck := info.Get()
		if ck.caption == "" && ck.dims == "" {
			return
		}
		ui.Row().
			Key("lightbox-caption-bar").
			Style(
				style.Position(style.Absolute),
				style.Left(func() float32 { return max(float32(12), lightboxSafeArea(c).Left+12) }),
				style.Right(func() float32 { return max(float32(12), lightboxSafeArea(c).Right+12) }),
				style.Bottom(func() float32 {
					sa := lightboxSafeArea(c)
					if isNarrow.Get() {
						return max(float32(10), sa.Bottom+8) + narrowBottomBarH + 8
					}
					return max(float32(16), sa.Bottom+12)
				}),
				style.Justify(style.Center),
			).
			PassThrough(true).
			Children(func() {
				pill := ui.Row().
					Style(
						style.Padding(6, 14),
						style.Gap(10),
						style.Align(style.Center),
						style.Radius(99),
						style.Background(style.RGBA(16, 18, 23, 0.78)),
						style.BorderWidth(1),
						style.BorderColor(style.RGBA(255, 255, 255, 0.12)),
						style.MaxWidth(style.Percent(100)),
					).
					OnClick(func() {})
				pill.Children(func() {
					if ck.caption != "" {
						ui.Text(ck.caption).Style(
							style.FontSize(12.5),
							style.TextColor(style.Hex("#F5F4F0")),
							style.NoWrap(true),
							style.Ellipsis("…"),
							style.Shrink(1),
							style.MinWidth(0),
							style.MaxWidth(func() float32 {
								if c == nil {
									return 480
								}
								w := c.Size().Get().Width
								sa := lightboxSafeArea(c)
								if w > 0 && w < narrowBreakWidth {
									return max(120, w-sa.Left-sa.Right-130)
								}
								return 480
							}),
						)
					}
					if ck.dims != "" {
						ui.Text(ck.dims).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(style.Hex("#A4A6AC")), style.NoWrap(true), style.NoShrink(true))
					}
				})
			})
	})
}

func (o *Overlay) resetView() {
	o.store.UpdateDomains(state.DomainOverlay, func(st *state.State) {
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
	o.store.UpdateDomains(state.DomainOverlay, func(st *state.State) {
		if !st.Lightbox.Open {
			return
		}
		st.Lightbox.Zoom = z
	})
}

func (o *Overlay) handleCopy(cur state.LightboxImage, entry *cachedImage, c *ui.Context) {
	if entry != nil && len(entry.rawBytes) > 0 {
		pngData, err := ensurePNG(entry)
		if err == nil && len(pngData) > 0 {
			fn := o.copyImageFn
			if fn == nil {
				fn = defaultCopyImage
			}
			if err := fn(pngData, c); err == nil {
				o.store.PushToast("已复制图片到剪贴板", state.ToastSuccess, 2*time.Second)
				return
			}
		}
	}
	if target := o.resolvedURL(cur); target != "" {
		if c != nil {
			c.WriteClipboard(target)
		}
		o.store.PushToast("已复制图片链接", state.ToastInfo, 2*time.Second)
	}
}

func (o *Overlay) handleOpenOriginal(cur state.LightboxImage, entry *cachedImage, c *ui.Context) {
	rawURL := strings.TrimSpace(cur.URL)
	var baseURL string
	if o.client != nil {
		baseURL, _ = o.client.Endpoint()
	}

	// Authenticated Astrorder API endpoints (/api/v1/attachments/..., /api/v1/files/raw, etc.)
	// or bytes-only images MUST NOT be opened bare in an external browser (which causes HTTP 401
	// or leaks long-lived tokens via query params). Instead, materialize authenticated bytes to
	// a local temporary file (desktop/iOS) or trigger a Blob download (WASM).
	if rawURL == "" || isProtectedAPIAssetURL(rawURL, baseURL) {
		var rawBytes []byte
		if entry != nil && len(entry.rawBytes) > 0 {
			rawBytes = append([]byte(nil), entry.rawBytes...)
		} else if len(cur.Bytes) > 0 {
			rawBytes = append([]byte(nil), cur.Bytes...)
		}
		filename := buildOriginalFilename(cur, rawBytes)
		if len(rawBytes) > 0 {
			o.openAuthenticatedImageBytes(filename, rawBytes, c)
			return
		}
		if o.client == nil || rawURL == "" {
			o.store.PushToast("原图尚未加载完成，请稍后重试", state.ToastWarning, 3*time.Second)
			return
		}
		o.store.PushToast("正在下载鉴权原图…", state.ToastInfo, 2*time.Second)
		go func(img state.LightboxImage, u string) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			fetched, err := o.client.FetchBytes(ctx, u)
			if err != nil || len(fetched) == 0 {
				msg := "下载原图失败"
				if err != nil {
					msg += ": " + err.Error()
				}
				o.store.PushToast(msg, state.ToastWarning, 3*time.Second)
				return
			}
			fname := buildOriginalFilename(img, fetched)
			o.openAuthenticatedImageBytes(fname, fetched, c)
		}(cur, rawURL)
		return
	}

	target := o.resolvedURL(cur)
	if target == "" {
		return
	}
	fn := o.openExternalFn
	if fn == nil {
		fn = defaultOpenExternal
	}
	if err := fn(target, c); err != nil {
		o.store.PushToast("无法打开原图: "+err.Error(), state.ToastWarning, 3*time.Second)
	}
}

func (o *Overlay) openAuthenticatedImageBytes(filename string, rawBytes []byte, c *ui.Context) {
	fn := o.openLocalFileFn
	if fn == nil {
		fn = defaultOpenLocalImage
	}
	var localPath string
	if runtime.GOOS != "js" {
		p, err := writeLightboxTempImage(filename, rawBytes)
		if err != nil {
			o.store.PushToast("无法保存临时原图: "+err.Error(), state.ToastWarning, 3*time.Second)
			return
		}
		localPath = p
	}
	if err := fn(localPath, filename, rawBytes, c); err != nil {
		o.store.PushToast("无法打开原图: "+err.Error(), state.ToastWarning, 3*time.Second)
	}
}

func isProtectedAPIAssetURL(rawURL, clientBaseURL string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	low := strings.ToLower(u)
	if strings.HasPrefix(low, "data:") {
		return true
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return strings.HasPrefix(low, "/api/v1/")
	}
	p := strings.ToLower(strings.TrimSpace(parsed.Path))
	if !strings.HasPrefix(p, "/api/v1/") {
		return false
	}
	// Relative /api/v1/... always belongs to our authenticated backend.
	if parsed.Scheme == "" && parsed.Host == "" {
		return true
	}
	// Absolute URL pointing at the active Astrorder backend also requires Bearer auth.
	if base := strings.TrimSpace(clientBaseURL); base != "" {
		if bp, bErr := url.Parse(base); bErr == nil && bp.Host != "" && strings.EqualFold(bp.Host, parsed.Host) {
			return true
		}
	}
	return strings.HasPrefix(p, "/api/v1/attachments/") || strings.HasPrefix(p, "/api/v1/files/raw")
}

func buildOriginalFilename(cur state.LightboxImage, rawBytes []byte) string {
	base := bridge.SanitizeDownloadFilename(imageTitle(cur))
	if base == "" || base == "download.bin" || base == "图片预览" {
		base = "image"
	}
	if ext := strings.ToLower(path.Ext(base)); ext == "" {
		base += detectImageExt(rawBytes)
	}
	return base
}

func detectImageExt(raw []byte) string {
	if len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return ".png"
	}
	if len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff {
		return ".jpg"
	}
	if len(raw) >= 6 && (string(raw[:6]) == "GIF87a" || string(raw[:6]) == "GIF89a") {
		return ".gif"
	}
	if len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return ".webp"
	}
	if len(raw) > 0 {
		trimmed := bytes.TrimSpace(raw)
		if bytes.HasPrefix(trimmed, []byte("<svg")) || bytes.HasPrefix(trimmed, []byte("<?xml")) {
			return ".svg"
		}
		switch strings.ToLower(http.DetectContentType(raw)) {
		case "image/jpeg":
			return ".jpg"
		case "image/gif":
			return ".gif"
		case "image/webp":
			return ".webp"
		case "image/svg+xml":
			return ".svg"
		}
	}
	return ".png"
}

func writeLightboxTempImage(filename string, raw []byte) (string, error) {
	dir := filepath.Join(os.TempDir(), "astrorder-lightbox")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	pruneLightboxTempDir(dir)
	clean := bridge.SanitizeDownloadFilename(filename)
	ext := filepath.Ext(clean)
	stem := strings.TrimSuffix(clean, ext)
	if stem == "" {
		stem = "image"
	}
	if ext == "" {
		ext = detectImageExt(raw)
	}
	f, err := os.CreateTemp(dir, stem+"-*"+ext)
	if err != nil {
		return "", err
	}
	tmpPath := f.Name()
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func pruneLightboxTempDir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) < maxLightboxTempFiles {
		return
	}
	type agedFile struct {
		path string
		mod  time.Time
	}
	files := make([]agedFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, iErr := e.Info()
		if iErr != nil {
			continue
		}
		files = append(files, agedFile{
			path: filepath.Join(dir, e.Name()),
			mod:  info.ModTime(),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].mod.Before(files[j].mod)
	})
	removeCount := len(files) - (maxLightboxTempFiles - 1)
	for i := 0; i < removeCount && i < len(files); i++ {
		_ = os.Remove(files[i].path)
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

func (o *Overlay) ensureImage(img state.LightboxImage) *cachedImage {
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

	go o.fetchAndDecode(key, img.URL)
	return &cp
}

func (o *Overlay) retryImage(img state.LightboxImage) {
	key := o.cacheKeyFor(img)
	o.mu.Lock()
	delete(o.cache, key)
	o.mu.Unlock()
	_ = o.ensureImage(img)
	o.localRev().Bump()
}

func (o *Overlay) fetchAndDecode(key, imgURL string) {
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
	o.localRev().Notify()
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

func defaultOpenExternal(targetURL string, c *ui.Context) (err error) {
	return bridge.OpenExternal(targetURL, c)
}

func defaultOpenLocalImage(localPath, filename string, rawBytes []byte, c *ui.Context) (err error) {
	if runtime.GOOS == "js" {
		mimeType := bridge.DetectDownloadMIME(filename, rawBytes)
		return bridge.TriggerBrowserDownload(filename, mimeType, rawBytes)
	}
	if strings.TrimSpace(localPath) == "" {
		return fmt.Errorf("临时原图路径为空")
	}
	defer func() {
		if r := recover(); r != nil {
			if c != nil {
				c.OpenURL("file://" + filepath.ToSlash(localPath))
			}
			err = nil
		}
	}()
	if !mygo.App.IsReady() {
		if c != nil {
			c.OpenURL("file://" + filepath.ToSlash(localPath))
		}
		return nil
	}
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		if sErr := mygo.Share(mygo.ShareOptions{
			Files: []string{localPath},
			Title: filename,
		}); sErr == nil {
			return nil
		}
	}
	return mygo.Shell.OpenPath(localPath)
}

func defaultCopyImage(pngBytes []byte, c *ui.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			// Headless ui.Tester has no running mygo.App loop; write through Context clipboard instead.
			if c != nil {
				c.Clipboard().SetData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
			}
			err = nil
		}
	}()
	if err = mygo.Clipboard.WriteImage(pngBytes); err != nil {
		// Fall back to window Context clipboard (e.g. WASM or unstarted loop).
		if c != nil {
			c.Clipboard().SetData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
		}
		return nil
	}
	return nil
}
