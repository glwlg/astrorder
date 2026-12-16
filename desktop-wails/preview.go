package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/riff"
	"golang.org/x/image/webp"
)

type PreviewPayload struct {
	Images []string `json:"images"`
	Index  int      `json:"index"`
}
type PreviewService struct {
	shell   *ShellService
	mu      sync.Mutex
	window  *application.WebviewWindow
	payload PreviewPayload
}

func parsePreviewDataURI(data string) (string, []byte, error) {
	if len(data) > 32<<20 {
		return "", nil, errors.New("image is too large")
	}
	header, body, ok := strings.Cut(data, ",")
	if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
		return "", nil, errors.New("invalid image data")
	}
	mediaType := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64"))
	raw, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return "", nil, err
	}
	return mediaType, raw, nil
}

// decodeAnimatedWebPFirstFrame extracts the first ANMF frame from an animated
// WebP container and decodes it via golang.org/x/image/webp so animated WebP
// previews, clipboard copies, and PNG/JPEG exports all work cleanly.
func decodeAnimatedWebPFirstFrame(raw []byte) (image.Image, error) {
	formType, r, err := riff.NewReader(bytes.NewReader(raw))
	if err != nil || formType != (riff.FourCC{'W', 'E', 'B', 'P'}) {
		return nil, errors.New("webp: invalid animated container")
	}
	fccVP8X := riff.FourCC{'V', 'P', '8', 'X'}
	fccANMF := riff.FourCC{'A', 'N', 'M', 'F'}
	isAnimated := false
	for {
		chunkID, chunkLen, chunkData, nextErr := r.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return nil, nextErr
		}
		switch chunkID {
		case fccVP8X:
			if chunkLen != 10 {
				return nil, errors.New("webp: invalid VP8X chunk")
			}
			var hdr [10]byte
			if _, err := io.ReadFull(chunkData, hdr[:]); err != nil {
				return nil, err
			}
			if hdr[0]&(1<<1) != 0 {
				isAnimated = true
			}
		case fccANMF:
			if !isAnimated || chunkLen <= 16 || chunkLen > 32<<20 {
				return nil, errors.New("webp: invalid ANMF frame")
			}
			frameBuf := make([]byte, chunkLen)
			if _, err := io.ReadFull(chunkData, frameBuf); err != nil {
				return nil, err
			}
			frameW := uint32(frameBuf[6]) | uint32(frameBuf[7])<<8 | uint32(frameBuf[8])<<16
			frameH := uint32(frameBuf[9]) | uint32(frameBuf[10])<<8 | uint32(frameBuf[11])<<16
			if int64(frameW+1)*int64(frameH+1) > 40_000_000 {
				return nil, errors.New("image dimensions are too large")
			}
			bitstream := frameBuf[16:]
			if len(bitstream) < 8 {
				return nil, errors.New("webp: truncated ANMF bitstream")
			}
			// Build a standalone single-frame RIFF WEBP wrapper for x/image/webp.
			var synth bytes.Buffer
			synth.WriteString("RIFF")
			var sizeBuf [4]byte
			synth.Write(sizeBuf[:])
			synth.WriteString("WEBP")
			if bytes.HasPrefix(bitstream, []byte("ALPH")) {
				// VP8X header with alpha flag (bit 4) + frame canvas width/height.
				var vp8x [18]byte
				copy(vp8x[0:4], "VP8X")
				binary.LittleEndian.PutUint32(vp8x[4:8], 10)
				vp8x[8] = 1 << 4
				copy(vp8x[12:15], frameBuf[6:9])
				copy(vp8x[15:18], frameBuf[9:12])
				synth.Write(vp8x[:])
			}
			synth.Write(bitstream)
			if synth.Len()%2 != 0 {
				synth.WriteByte(0)
			}
			out := synth.Bytes()
			binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
			return webp.Decode(bytes.NewReader(out))
		}
	}
	return nil, errors.New("webp: no decodable frame found")
}

func decodePreview(data string) (image.Image, error) {
	_, raw, err := parsePreviewDataURI(data)
	if err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return nil, errors.New("image dimensions are too large")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil && format == "webp" {
		return decodeAnimatedWebPFirstFrame(raw)
	}
	return img, err
}
func (p *PreviewService) open(payload PreviewPayload) error {
	if len(payload.Images) == 0 || len(payload.Images) > 32 {
		return errors.New("invalid image count")
	}
	total := 0
	for _, data := range payload.Images {
		total += len(data)
		if total > 64<<20 {
			return errors.New("preview is too large")
		}
		if _, err := decodePreview(data); err != nil {
			return err
		}
	}
	if payload.Index < 0 || payload.Index >= len(payload.Images) {
		payload.Index = 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.payload = payload
	if p.window == nil {
		p.window = p.shell.app.Window.NewWithOptions(application.WebviewWindowOptions{Name: "preview", Title: "图片预览", Width: 1100, Height: 760, URL: "/image-preview.html", Hidden: true, Frameless: true, DisableResize: true, BackgroundColour: application.NewRGB(12, 13, 16), Windows: application.WindowsWindow{HiddenOnTaskbar: true}})
		p.window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { e.Cancel(); go p.close() })
	}
	if p.shell != nil {
		refreshScreensPlatform(p.shell.app)
	}
	p.window.SetBounds(p.shell.window.Bounds())
	attachPreviewOwnerPlatform(p.window, p.shell.window)
	p.window.Show().Focus()
	attachPreviewOwnerPlatform(p.window, p.shell.window)
	nudgeWebView2BoundsIfDirty(p.window)
	p.window.ExecJS("window.dispatchEvent(new Event('preview-update'))")
	return nil
}

func (p *PreviewService) isVisible() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	win := p.window
	p.mu.Unlock()
	return win != nil && win.IsVisible()
}

func (p *PreviewService) focusIfVisible() {
	if p == nil {
		return
	}
	p.mu.Lock()
	win := p.window
	var mainWin *application.WebviewWindow
	if p.shell != nil {
		mainWin = p.shell.window
	}
	p.mu.Unlock()
	if win == nil || !win.IsVisible() {
		return
	}
	if mainWin != nil {
		attachPreviewOwnerPlatform(win, mainWin)
		win.SetBounds(mainWin.Bounds())
	}
	win.Show().Focus()
	nudgeWebView2BoundsIfDirty(win)
}

func (p *PreviewService) onDisplayChanged() {
	p.mu.Lock()
	win := p.window
	var mainWin *application.WebviewWindow
	if p.shell != nil {
		mainWin = p.shell.window
	}
	p.mu.Unlock()
	if win == nil || mainWin == nil {
		return
	}
	win.SetBounds(mainWin.Bounds())
	if win.IsVisible() {
		nudgeWebView2Bounds(win)
	} else {
		markWindowDisplayDirty(win)
	}
}
func (p *PreviewService) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.window != nil {
		p.window.Hide()
	}
	p.payload = PreviewPayload{}
	if p.shell.window != nil && p.shell.window.IsVisible() {
		p.shell.window.Focus()
	}
}
func (p *PreviewService) authorize(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return requireWindow(ctx, p.window)
}
func (p *PreviewService) Data(ctx context.Context) (PreviewPayload, error) {
	if err := p.authorize(ctx); err != nil {
		return PreviewPayload{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.payload, nil
}
func (p *PreviewService) Close(ctx context.Context) error {
	if err := p.authorize(ctx); err != nil {
		return err
	}
	p.close()
	return nil
}
func (p *PreviewService) currentRaw(index int) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if index < 0 || index >= len(p.payload.Images) {
		return "", errors.New("invalid image index")
	}
	return p.payload.Images[index], nil
}
func (p *PreviewService) current(index int) (image.Image, error) {
	data, err := p.currentRaw(index)
	if err != nil {
		return nil, err
	}
	return decodePreview(data)
}
func (p *PreviewService) Copy(ctx context.Context, index int) (bool, error) {
	if err := p.authorize(ctx); err != nil {
		return false, err
	}
	img, err := p.current(index)
	if err != nil {
		return false, err
	}
	return copyImageToClipboard(img, uintptr(p.window.NativeWindow()))
}
func (p *PreviewService) Save(ctx context.Context, index int) (bool, error) {
	if err := p.authorize(ctx); err != nil {
		return false, err
	}
	data, err := p.currentRaw(index)
	if err != nil {
		return false, err
	}
	mediaType, raw, err := parsePreviewDataURI(data)
	if err != nil {
		return false, err
	}
	img, err := decodePreview(data)
	if err != nil {
		return false, err
	}
	dialog := p.shell.app.Dialog.SaveFile().AttachToWindow(p.window).SetMessage("保存图片")
	if mediaType == "image/webp" {
		dialog = dialog.SetFilename(fmt.Sprintf("astrorder-image-%d.webp", time.Now().UnixMilli())).
			AddFilter("WebP 图像", "*.webp").
			AddFilter("PNG 图像", "*.png").
			AddFilter("JPEG 图像", "*.jpg;*.jpeg")
	} else {
		dialog = dialog.SetFilename(fmt.Sprintf("astrorder-image-%d.png", time.Now().UnixMilli())).
			AddFilter("PNG 图像", "*.png").
			AddFilter("JPEG 图像", "*.jpg;*.jpeg")
	}
	name, err := dialog.PromptForSingleSelection()
	if err != nil || name == "" {
		return false, err
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && !(ext == ".webp" && mediaType == "image/webp") {
		if mediaType == "image/webp" {
			return false, errors.New("请选择 WebP、PNG 或 JPEG 格式")
		}
		return false, errors.New("请选择 PNG 或 JPEG 格式")
	}
	f, err := os.Create(name)
	if err != nil {
		return false, err
	}
	switch ext {
	case ".webp":
		_, err = f.Write(raw)
	case ".png":
		err = png.Encode(f, img)
	default:
		err = jpeg.Encode(f, img, &jpeg.Options{Quality: 90})
	}
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	return closeErr == nil, closeErr
}
