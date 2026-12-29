package browser

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"sort"
	"strings"
)

// RedactionBox describes a pixel-space rectangle on a screenshot to replace with a clear redaction badge.
type RedactionBox struct {
	X             int
	Y             int
	W             int
	H             int
	Placeholder   string // e.g. "[REDACTED:CORP#1]"
	CompactLabel  string // e.g. "[R:CORP#1]"
	CategoryGroup string // custom | secret | pii | selector
}

type badgePalette struct {
	Fill   color.RGBA
	Border color.RGBA
	Accent color.RGBA
	Text   color.RGBA
}

func paletteForGroup(group string) badgePalette {
	switch group {
	case "secret":
		return badgePalette{
			Fill:   color.RGBA{R: 254, G: 242, B: 242, A: 255},
			Border: color.RGBA{R: 239, G: 68, B: 68, A: 255},
			Accent: color.RGBA{R: 220, G: 38, B: 38, A: 255},
			Text:   color.RGBA{R: 153, G: 27, B: 27, A: 255},
		}
	case "pii":
		return badgePalette{
			Fill:   color.RGBA{R: 236, G: 254, B: 255, A: 255},
			Border: color.RGBA{R: 6, G: 182, B: 212, A: 255},
			Accent: color.RGBA{R: 8, G: 145, B: 178, A: 255},
			Text:   color.RGBA{R: 21, G: 94, B: 117, A: 255},
		}
	case "selector":
		return badgePalette{
			Fill:   color.RGBA{R: 255, G: 251, B: 235, A: 255},
			Border: color.RGBA{R: 245, G: 158, B: 11, A: 255},
			Accent: color.RGBA{R: 217, G: 119, B: 6, A: 255},
			Text:   color.RGBA{R: 146, G: 64, B: 14, A: 255},
		}
	default: // "custom" (公司数据 / 你的词)
		return badgePalette{
			Fill:   color.RGBA{R: 238, G: 242, B: 255, A: 255},
			Border: color.RGBA{R: 99, G: 102, B: 241, A: 255},
			Accent: color.RGBA{R: 79, G: 70, B: 229, A: 255},
			Text:   color.RGBA{R: 49, G: 46, B: 129, A: 255},
		}
	}
}

// RenderRedactedScreenshot draws crisp, legible replacement text pills (or solid masks)
// over every sensitive bounding box directly on screenshot pixels. Zero DOM mutation, zero page flicker.
func RenderRedactedScreenshot(
	imgBase64 string,
	mimeType string,
	boxes []RedactionBox,
	renderMode string,
	showBanner bool,
	fullPageNotice string,
	totalHits int,
	samplePlaceholder string,
) (string, string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(imgBase64))
	if err != nil || len(raw) == 0 {
		return imgBase64, mimeType, fmt.Errorf("decode screenshot: %w", err)
	}
	srcImg, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return imgBase64, mimeType, fmt.Errorf("decode image format: %w", err)
	}

	bounds := srcImg.Bounds()
	rgba := image.NewRGBA(bounds)
	draw.Draw(rgba, bounds, srcImg, bounds.Min, draw.Src)

	if fullPageNotice != "" {
		fillSolidRect(rgba, bounds, color.RGBA{R: 245, G: 246, B: 250, A: 255})
		// Draw subtle centered protection card
		cw := minInt(bounds.Dx()-48, 680)
		ch := 96
		if cw > 140 && bounds.Dy() > ch+20 {
			cx := bounds.Min.X + (bounds.Dx()-cw)/2
			cy := bounds.Min.Y + (bounds.Dy()-ch)/2
			card := image.Rect(cx, cy, cx+cw, cy+ch)
			pal := paletteForGroup("selector")
			drawRoundedPill(rgba, card, 10, pal.Fill, pal.Border, pal.Accent)
			drawCenteredText(rgba, image.Rect(cx+16, cy+16, cx+cw-16, cy+52), fullPageNotice, 2, pal.Text)
			drawCenteredText(rgba, image.Rect(cx+16, cy+52, cx+cw-16, cy+84), "PROTECTED BY ASTRORDER LOCAL REDACTION POLICY", 1, pal.Accent)
		}
	} else {
		// Sort boxes top-to-bottom, left-to-right for deterministic rendering
		ordered := make([]RedactionBox, len(boxes))
		copy(ordered, boxes)
		sort.SliceStable(ordered, func(i, j int) bool {
			if ordered[i].Y != ordered[j].Y {
				return ordered[i].Y < ordered[j].Y
			}
			return ordered[i].X < ordered[j].X
		})

		for _, box := range ordered {
			if box.W <= 0 || box.H <= 0 {
				continue
			}
			// Add 2px safety margin so anti-aliased fringes of original glyphs never leak
			r := image.Rect(box.X-2, box.Y-2, box.X+box.W+2, box.Y+box.H+2).Intersect(bounds)
			if r.Empty() {
				continue
			}
			pal := paletteForGroup(box.CategoryGroup)
			if renderMode == "mask" {
				drawRoundedPill(rgba, r, 3, color.RGBA{R: 30, G: 34, B: 46, A: 255}, color.RGBA{R: 71, G: 85, B: 105, A: 255}, pal.Accent)
				continue
			}
			// Label mode: ensure legible vertical height without overflowing bounds
			if r.Dy() < 16 && bounds.Dy() >= 16 {
				midY := (r.Min.Y + r.Max.Y) / 2
				r.Min.Y = maxInt(bounds.Min.Y, midY-8)
				r.Max.Y = minInt(bounds.Max.Y, r.Min.Y+16)
			}
			drawRoundedPill(rgba, r, 4, pal.Fill, pal.Border, pal.Accent)
			drawBestFitLabel(rgba, r, box.Placeholder, box.CompactLabel, pal.Text)
		}

		if showBanner && totalHits > 0 && bounds.Dx() >= 260 && bounds.Dy() >= 60 {
			bannerText := fmt.Sprintf("ASTRORDER REDACTED %d ITEMS LOCALLY", totalHits)
			if samplePlaceholder != "" && isPureASCII(samplePlaceholder) {
				candidate := fmt.Sprintf("ASTRORDER REDACTED %d ITEMS (E.G. %s) - DO NOT GUESS ORIGINALS", totalHits, samplePlaceholder)
				if measureTextWidth(candidate, 1)+28 <= bounds.Dx()-24 {
					bannerText = candidate
				}
			}
			scale := 1
			if bounds.Dx() >= 1100 && measureTextWidth(bannerText, 2)+36 <= bounds.Dx()-24 {
				scale = 2
			}
			bh := 10 + 7*scale
			stripH := bh + 8
			// Extend canvas upward by stripH instead of painting over the page header!
			extended := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()+stripH))
			fillSolidRect(extended, image.Rect(0, 0, bounds.Dx(), stripH), color.RGBA{R: 24, G: 27, B: 38, A: 255})
			fillSolidRect(extended, image.Rect(0, stripH-1, bounds.Dx(), stripH), color.RGBA{R: 99, G: 102, B: 241, A: 255})
			draw.Draw(extended, image.Rect(0, stripH, bounds.Dx(), bounds.Dy()+stripH), rgba, bounds.Min, draw.Src)
			drawCenteredText(extended, image.Rect(12, 0, bounds.Dx()-12, stripH-1), bannerText, scale, color.RGBA{R: 244, G: 246, B: 255, A: 255})
			rgba = extended
		}
	}

	var buf bytes.Buffer
	outMime := strings.TrimSpace(mimeType)
	if format == "png" || strings.Contains(strings.ToLower(outMime), "png") {
		if err := png.Encode(&buf, rgba); err != nil {
			return imgBase64, mimeType, err
		}
		outMime = "image/png"
	} else {
		if err := jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 86}); err != nil {
			return imgBase64, mimeType, err
		}
		outMime = "image/jpeg"
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), outMime, nil
}

// RenderSampleRedactionPreview renders a compact synthetic visual card showing how
// matched phrases are replaced with crisp text labels on screenshots (used in UI test sandbox).
func RenderSampleRedactionPreview(items []RedactedHitItem, cfg RedactionConfig) string {
	const w, h = 560, 156
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	// Clean light browser canvas card
	fillSolidRect(rgba, rgba.Bounds(), color.RGBA{R: 250, G: 249, B: 246, A: 255})
	// Subtle browser address header strip
	fillSolidRect(rgba, image.Rect(0, 0, w, 34), color.RGBA{R: 240, G: 238, B: 232, A: 255})
	fillSolidRect(rgba, image.Rect(0, 33, w, 34), color.RGBA{R: 218, G: 215, B: 207, A: 255})
	drawTextAt(rgba, 14, 13, "BROWSER PREVIEW -> MODEL OUTPUT (LOCAL TEXT REPLACEMENT)", 1, color.RGBA{R: 92, G: 90, B: 85, A: 255})

	// Layout up to 6 badges in 2 neat rows
	x := 16
	y := 52
	totalHits := 0
	samplePH := ""
	shown := 0
	for _, item := range items {
		totalHits += item.Count
		if samplePH == "" {
			samplePH = item.Placeholder
		}
		if shown >= 6 {
			continue
		}
		label := item.Placeholder
		tw := measureTextWidth(label, 2)
		scale := 2
		bw := tw + 22
		bh := 28
		if bw > w-32 {
			scale = 1
			bw = minInt(w-32, measureTextWidth(label, 1)+18)
			bh = 22
		}
		if x+bw > w-16 {
			x = 16
			y += 38
		}
		if y+bh > h-12 {
			break
		}
		pal := paletteForGroup(item.CategoryGroup)
		r := image.Rect(x, y, x+bw, y+bh)
		if cfg.RenderMode == "mask" {
			drawRoundedPill(rgba, r, 4, color.RGBA{R: 30, G: 34, B: 46, A: 255}, color.RGBA{R: 71, G: 85, B: 105, A: 255}, pal.Accent)
		} else {
			drawRoundedPill(rgba, r, 5, pal.Fill, pal.Border, pal.Accent)
			drawCenteredText(rgba, r, label, scale, pal.Text)
		}
		x += bw + 10
		shown++
	}
	if shown == 0 {
		drawTextAt(rgba, 16, 68, "NO SENSITIVE MATCHES DETECTED IN SAMPLE TEXT", 1, color.RGBA{R: 120, G: 118, B: 112, A: 255})
	} else if cfg.ShowBanner {
		banner := fmt.Sprintf("ASTRORDER REDACTED %d ITEMS LOCALLY", totalHits)
		br := image.Rect(16, h-28, minInt(w-16, 16+measureTextWidth(banner, 1)+22), h-8)
		drawRoundedPill(rgba, br, 8, color.RGBA{R: 24, G: 27, B: 38, A: 240}, color.RGBA{R: 99, G: 102, B: 241, A: 255}, color.RGBA{R: 129, G: 140, B: 248, A: 255})
		drawCenteredText(rgba, br, banner, 1, color.RGBA{R: 244, G: 246, B: 255, A: 255})
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func fillSolidRect(dst *image.RGBA, r image.Rectangle, c color.RGBA) {
	inter := r.Intersect(dst.Bounds())
	if inter.Empty() {
		return
	}
	draw.Draw(dst, inter, image.NewUniform(c), image.Point{}, draw.Src)
}

func blendPixel(dst *image.RGBA, x, y int, c color.RGBA) {
	if !image.Pt(x, y).In(dst.Bounds()) {
		return
	}
	if c.A == 255 {
		dst.SetRGBA(x, y, c)
		return
	}
	bg := dst.RGBAAt(x, y)
	a := uint32(c.A)
	inv := 255 - a
	dst.SetRGBA(x, y, color.RGBA{
		R: uint8((uint32(c.R)*a + uint32(bg.R)*inv) / 255),
		G: uint8((uint32(c.G)*a + uint32(bg.G)*inv) / 255),
		B: uint8((uint32(c.B)*a + uint32(bg.B)*inv) / 255),
		A: 255,
	})
}

func drawRoundedPill(dst *image.RGBA, r image.Rectangle, radius int, fill, border, accent color.RGBA) {
	inter := r.Intersect(dst.Bounds())
	if inter.Empty() {
		return
	}
	w, h := r.Dx(), r.Dy()
	rad := minInt(radius, minInt(w/2, h/2))
	accentW := 3
	if w < 18 {
		accentW = 2
	}

	for y := inter.Min.Y; y < inter.Max.Y; y++ {
		for x := inter.Min.X; x < inter.Max.X; x++ {
			lx := x - r.Min.X
			ly := y - r.Min.Y
			if !insideRoundedRect(lx, ly, w, h, rad) {
				continue
			}
			isBorder := lx == 0 || lx == w-1 || ly == 0 || ly == h-1 || !insideRoundedRect(lx, ly, w, h, rad-1) && (lx < rad || lx >= w-rad) && (ly < rad || ly >= h-rad)
			if isBorder {
				blendPixel(dst, x, y, border)
			} else if lx <= accentW {
				blendPixel(dst, x, y, accent)
			} else {
				blendPixel(dst, x, y, fill)
			}
		}
	}
}

func insideRoundedRect(lx, ly, w, h, rad int) bool {
	if rad <= 0 {
		return lx >= 0 && lx < w && ly >= 0 && ly < h
	}
	if lx >= rad && lx < w-rad {
		return true
	}
	if ly >= rad && ly < h-rad {
		return true
	}
	var cx, cy int
	if lx < rad {
		cx = rad
	} else {
		cx = w - rad - 1
	}
	if ly < rad {
		cy = rad
	} else {
		cy = h - rad - 1
	}
	dx := float64(lx - cx)
	dy := float64(ly - cy)
	return math.Hypot(dx, dy) <= float64(rad)+0.35
}

func drawBestFitLabel(dst *image.RGBA, r image.Rectangle, fullLabel, compactLabel string, c color.RGBA) {
	availW := r.Dx() - 10
	availH := r.Dy() - 4
	if availW < 8 || availH < 7 {
		return
	}

	candidates := []string{fullLabel}
	if compactLabel != "" && compactLabel != fullLabel {
		candidates = append(candidates, compactLabel)
	}
	candidates = append(candidates, "[REDACTED]", "[R]", "***")

	// Prefer scale 2 on tall boxes when text fits comfortably
	for _, scale := range []int{2, 1} {
		if 7*scale > availH {
			continue
		}
		for _, cand := range candidates {
			if measureTextWidth(cand, scale) <= availW {
				drawCenteredText(dst, image.Rect(r.Min.X+4, r.Min.Y, r.Max.X-2, r.Max.Y), cand, scale, c)
				return
			}
		}
	}
	// Last resort: clip to available characters at scale 1
	maxChars := availW / 6
	if maxChars >= 1 {
		txt := fullLabel
		if len(txt) > maxChars {
			txt = txt[:maxChars]
		}
		drawCenteredText(dst, image.Rect(r.Min.X+4, r.Min.Y, r.Max.X-2, r.Max.Y), txt, 1, c)
	}
}

func measureTextWidth(s string, scale int) int {
	if s == "" {
		return 0
	}
	return len(s)*6*scale - scale
}

func drawCenteredText(dst *image.RGBA, r image.Rectangle, text string, scale int, c color.RGBA) {
	tw := measureTextWidth(text, scale)
	th := 7 * scale
	x := r.Min.X + (r.Dx()-tw)/2
	y := r.Min.Y + (r.Dy()-th)/2
	drawTextAt(dst, x, y, text, scale, c)
}

func drawTextAt(dst *image.RGBA, startX, startY int, text string, scale int, c color.RGBA) {
	upper := strings.ToUpper(text)
	cx := startX
	for i := 0; i < len(upper); i++ {
		ch := upper[i]
		glyph, ok := font5x7[ch]
		if !ok {
			glyph = font5x7['?']
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for col := 0; col < 5; col++ {
				if (bits>>(4-col))&1 == 0 {
					continue
				}
				for sy := 0; sy < scale; sy++ {
					for sx := 0; sx < scale; sx++ {
						blendPixel(dst, cx+col*scale+sx, startY+row*scale+sy, c)
					}
				}
			}
		}
		cx += 6 * scale
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Crisp uppercase 5x7 bitmap font covering ASCII labels, brackets, digits, and punctuation.
var font5x7 = map[byte][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	'#': {0x0A, 0x0A, 0x1F, 0x0A, 0x1F, 0x0A, 0x0A},
	'%': {0x18, 0x19, 0x02, 0x04, 0x08, 0x13, 0x03},
	'&': {0x0C, 0x12, 0x14, 0x08, 0x15, 0x12, 0x0D},
	'(': {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02},
	')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'*': {0x00, 0x04, 0x15, 0x0E, 0x15, 0x04, 0x00},
	'+': {0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00},
	',': {0x00, 0x00, 0x00, 0x00, 0x04, 0x04, 0x08},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	'/': {0x01, 0x02, 0x04, 0x04, 0x08, 0x10, 0x00},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	'<': {0x02, 0x04, 0x08, 0x10, 0x08, 0x04, 0x02},
	'=': {0x00, 0x00, 0x1F, 0x00, 0x1F, 0x00, 0x00},
	'>': {0x08, 0x04, 0x02, 0x01, 0x02, 0x04, 0x08},
	'?': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04},
	'@': {0x0E, 0x11, 0x17, 0x15, 0x17, 0x10, 0x0E},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x11, 0x19, 0x15, 0x13, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'[': {0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E},
	']': {0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'|': {0x04, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
}
