package live

import (
	"bytes"
	"image"
	"image/jpeg"
	_ "image/png"
	"math"
	"sync"
	"time"
)

const (
	thumbW           = 96
	thumbH           = 60
	defaultDiffThres = 1.6 // mean absolute grayscale delta 0..255
	defaultHeartbeat = 6 * time.Second
	defaultMaxEdge   = 1280
	defaultJPEGQual  = 76
)

// FrameChangeGate filters consecutive screenshots so Gemini Live Duplex receives at most
// 1fps AND only sends frames when the screen visibly changed (or a periodic heartbeat elapsed).
type FrameChangeGate struct {
	mu          sync.Mutex
	threshold   float64
	heartbeat   time.Duration
	minInterval time.Duration
	maxEdge     int
	lastThumb   []uint8
	lastSentAt  time.Time
}

func NewFrameChangeGate(minInterval time.Duration) *FrameChangeGate {
	if minInterval <= 0 {
		minInterval = time.Second
	}
	return &FrameChangeGate{
		threshold:   defaultDiffThres,
		heartbeat:   defaultHeartbeat,
		minInterval: minInterval,
		maxEdge:     defaultMaxEdge,
	}
}

// Process decodes PNG/JPEG bytes, checks rate & grayscale change-gate, scales longest edge to <=1280px,
// and returns compact JPEG bytes ready for `input.video.append` when shouldSend is true.
func (g *FrameChangeGate) Process(raw []byte, now time.Time) (jpegBytes []byte, shouldSend bool, score float64, err error) {
	if len(raw) == 0 {
		return nil, false, 0, nil
	}
	g.mu.Lock()
	if !g.lastSentAt.IsZero() && now.Sub(g.lastSentAt) < g.minInterval {
		g.mu.Unlock()
		return nil, false, 0, nil
	}
	g.mu.Unlock()

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, false, 0, err
	}
	thumb := grayThumb(img, thumbW, thumbH)

	g.mu.Lock()
	score = thumbDiff(g.lastThumb, thumb)
	changed := score >= g.threshold
	heartbeatDue := g.lastSentAt.IsZero() || now.Sub(g.lastSentAt) >= g.heartbeat
	if !changed && !heartbeatDue {
		g.mu.Unlock()
		return nil, false, score, nil
	}
	g.lastThumb = thumb
	g.lastSentAt = now
	maxEdge := g.maxEdge
	g.mu.Unlock()

	scaled := downscaleNearest(img, maxEdge)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: defaultJPEGQual}); err != nil {
		return nil, false, score, err
	}
	return buf.Bytes(), true, score, nil
}

func grayThumb(img image.Image, w, h int) []uint8 {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return make([]uint8, w*h)
	}
	out := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		sy := b.Min.Y + y*sh/h
		for x := 0; x < w; x++ {
			sx := b.Min.X + x*sw/w
			r, g, bl, _ := img.At(sx, sy).RGBA()
			// BT.601 luminance (0..255)
			lum := (299*(r>>8) + 587*(g>>8) + 114*(bl>>8)) / 1000
			out[y*w+x] = uint8(lum)
		}
	}
	return out
}

func thumbDiff(a, b []uint8) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 255.0
	}
	var sum float64
	for i := range a {
		d := float64(a[i]) - float64(b[i])
		if d < 0 {
			d = -d
		}
		sum += d
	}
	return sum / float64(len(a))
}

func downscaleNearest(src image.Image, maxEdge int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || (sw <= maxEdge && sh <= maxEdge) {
		return src
	}
	scale := float64(maxEdge) / float64(sw)
	if sh > sw {
		scale = float64(maxEdge) / float64(sh)
	}
	dw := int(math.Max(1, math.Round(float64(sw)*scale)))
	dh := int(math.Max(1, math.Round(float64(sh)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + y*sh/dh
		for x := 0; x < dw; x++ {
			sx := b.Min.X + x*sw/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}
