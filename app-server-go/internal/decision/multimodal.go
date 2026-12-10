package decision

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/gif"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	// maxPreparedImageEdge caps the longest dimension for PNG/JPEG screenshots
	// before sending to System One multimodal models (keeps token count low & crisp).
	maxPreparedImageEdge = 1280
	// recompressThresholdBytes triggers JPEG downscaling/recompression for large PNG/JPEG payloads.
	recompressThresholdBytes = 512 * 1024
	// maxRawImageInputBytes guards against loading huge files into memory.
	maxRawImageInputBytes = 12 * 1024 * 1024
	// maxPassthroughImageBytes caps passthrough formats (WebP/GIF) that stdlib cannot re-encode.
	maxPassthroughImageBytes = 4 * 1024 * 1024
	// maxImagesPerEval caps images attached to a single decision evaluation.
	maxImagesPerEval = 4
)

// ImageInput describes an image to attach to a multimodal System One evaluation.
// Provide one of DataURI, Data (+ optional MediaType), or FilePath.
type ImageInput struct {
	MediaType string // e.g. "image/png", "image/jpeg", "image/webp"
	Data      []byte // raw image bytes
	DataURI   string // "data:image/...;base64,..." or raw base64 (when MediaType is set)
	FilePath  string // local image file path
}

// PreparedImage holds a normalized data URI and content hash ready for System One.
type PreparedImage struct {
	DataURI   string
	MediaType string
	SHA16     string
	ByteSize  int
}

// PrepareImage normalizes an ImageInput into a System One compatible data URI
// ("data:image/<fmt>;base64,..."), automatically downscaling oversized PNG/JPEG
// images using Go stdlib so multimodal decision calls stay fast and bounded.
func PrepareImage(in ImageInput) (PreparedImage, error) {
	raw, mediaType, err := loadRawImage(in)
	if err != nil {
		return PreparedImage{}, err
	}
	if len(raw) == 0 {
		return PreparedImage{}, errors.New("decision: empty image payload")
	}
	if len(raw) > maxRawImageInputBytes {
		return PreparedImage{}, fmt.Errorf("decision: image exceeds max input size (%d bytes)", maxRawImageInputBytes)
	}

	mediaType = normalizeImageMediaType(mediaType, raw)
	if mediaType == "" {
		return PreparedImage{}, errors.New("decision: unsupported image format")
	}

	// Compute stable hash over original bytes before optional lossy re-encoding
	// so callers uploading identical screenshots hit the same cache key.
	sum := sha256.Sum256(raw)
	sha16 := hex.EncodeToString(sum[:8])

	outBytes := raw
	outMedia := mediaType

	if mediaType == "image/png" || mediaType == "image/jpeg" {
		if resized, newMedia, ok := maybeResizeToJPEG(raw, mediaType); ok {
			outBytes = resized
			outMedia = newMedia
		}
	} else if len(outBytes) > maxPassthroughImageBytes {
		return PreparedImage{}, fmt.Errorf("decision: passthrough %s exceeds %d bytes", mediaType, maxPassthroughImageBytes)
	}

	encoded := base64.StdEncoding.EncodeToString(outBytes)
	dataURI := "data:" + outMedia + ";base64," + encoded
	return PreparedImage{
		DataURI:   dataURI,
		MediaType: outMedia,
		SHA16:     sha16,
		ByteSize:  len(outBytes),
	}, nil
}

// PrepareImages prepares up to maxImagesPerEval images, skipping completely empty entries.
func PrepareImages(inputs []ImageInput) ([]PreparedImage, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	out := make([]PreparedImage, 0, minInt(len(inputs), maxImagesPerEval))
	for _, in := range inputs {
		if len(in.Data) == 0 && strings.TrimSpace(in.DataURI) == "" && strings.TrimSpace(in.FilePath) == "" {
			continue
		}
		if len(out) >= maxImagesPerEval {
			break
		}
		prep, err := PrepareImage(in)
		if err != nil {
			return nil, err
		}
		out = append(out, prep)
	}
	return out, nil
}

func loadRawImage(in ImageInput) ([]byte, string, error) {
	media := strings.TrimSpace(in.MediaType)
	if len(in.Data) > 0 {
		return in.Data, media, nil
	}
	if uri := strings.TrimSpace(in.DataURI); uri != "" {
		if strings.HasPrefix(strings.ToLower(uri), "data:") {
			comma := strings.IndexByte(uri, ',')
			if comma < 0 {
				return nil, "", errors.New("decision: malformed image data URI")
			}
			header := uri[5:comma]
			payload := uri[comma+1:]
			if semi := strings.IndexByte(header, ';'); semi >= 0 {
				if m := strings.TrimSpace(header[:semi]); m != "" {
					media = m
				}
			} else if strings.TrimSpace(header) != "" {
				media = strings.TrimSpace(header)
			}
			decoded, err := decodeBase64Flexible(payload)
			if err != nil {
				return nil, "", fmt.Errorf("decision: decode image data URI: %w", err)
			}
			return decoded, media, nil
		}
		decoded, err := decodeBase64Flexible(uri)
		if err != nil {
			return nil, "", fmt.Errorf("decision: decode raw base64 image: %w", err)
		}
		return decoded, media, nil
	}
	if fp := strings.TrimSpace(in.FilePath); fp != "" {
		info, err := os.Stat(fp)
		if err != nil {
			return nil, "", fmt.Errorf("decision: stat image file: %w", err)
		}
		if info.Size() > maxRawImageInputBytes {
			return nil, "", fmt.Errorf("decision: image file exceeds max size (%d bytes)", maxRawImageInputBytes)
		}
		raw, err := os.ReadFile(fp)
		if err != nil {
			return nil, "", fmt.Errorf("decision: read image file: %w", err)
		}
		if media == "" {
			media = mediaTypeFromExt(filepath.Ext(fp))
		}
		return raw, media, nil
	}
	return nil, "", errors.New("decision: no image bytes, data URI, or file path supplied")
}

func decodeBase64Flexible(s string) ([]byte, error) {
	trimmed := strings.TrimSpace(s)
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}

func mediaTypeFromExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return ""
	}
}

func normalizeImageMediaType(declared string, raw []byte) string {
	sniffed := ""
	if len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		sniffed = "image/webp"
	} else {
		detected := http.DetectContentType(raw)
		if strings.HasPrefix(detected, "image/") {
			sniffed = detected
		}
	}
	candidate := strings.ToLower(strings.TrimSpace(declared))
	if semi := strings.IndexByte(candidate, ';'); semi >= 0 {
		candidate = strings.TrimSpace(candidate[:semi])
	}
	if candidate == "image/jpg" {
		candidate = "image/jpeg"
	}
	if sniffed != "" {
		candidate = sniffed
	}
	switch candidate {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return candidate
	default:
		return ""
	}
}

// maybeResizeToJPEG decodes PNG/JPEG and downscales to <= maxPreparedImageEdge (JPEG Q82)
// only when the image exceeds maxPreparedImageEdge or recompressThresholdBytes.
func maybeResizeToJPEG(raw []byte, mediaType string) ([]byte, string, bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", false
	}
	needsResize := cfg.Width > maxPreparedImageEdge || cfg.Height > maxPreparedImageEdge
	needsRecompress := len(raw) > recompressThresholdBytes
	if !needsResize && !needsRecompress {
		return nil, "", false
	}

	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", false
	}
	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, "", false
	}

	dstW, dstH := srcW, srcH
	if needsResize {
		if srcW >= srcH {
			dstW = maxPreparedImageEdge
			dstH = maxInt(1, int(float64(srcH)*float64(maxPreparedImageEdge)/float64(srcW)))
		} else {
			dstH = maxPreparedImageEdge
			dstW = maxInt(1, int(float64(srcW)*float64(maxPreparedImageEdge)/float64(srcH)))
		}
	}

	dst := resizeBilinearOpaque(src, dstW, dstH)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, "", false
	}
	// If original was already small enough in dimensions and JPEG got bigger, keep original.
	if !needsResize && buf.Len() >= len(raw) {
		return nil, "", false
	}
	return buf.Bytes(), "image/jpeg", true
}

// resizeBilinearOpaque resizes src to (dstW, dstH) over a crisp white backdrop so
// transparent PNG screenshots remain readable in JPEG output.
func resizeBilinearOpaque(src image.Image, dstW, dstH int) *image.RGBA {
	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)

	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y0 >= srcH {
			y0 = srcH - 1
		}
		if y1 >= srcH {
			y1 = srcH - 1
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		}

		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x0 >= srcW {
				x0 = srcW - 1
			}
			if x1 >= srcW {
				x1 = srcW - 1
			}
			fx := sx - float64(x0)
			if fx < 0 {
				fx = 0
			}

			r00, g00, b00 := sampleRGBOverWhite(src.At(bounds.Min.X+x0, bounds.Min.Y+y0))
			r10, g10, b10 := sampleRGBOverWhite(src.At(bounds.Min.X+x1, bounds.Min.Y+y0))
			r01, g01, b01 := sampleRGBOverWhite(src.At(bounds.Min.X+x0, bounds.Min.Y+y1))
			r11, g11, b11 := sampleRGBOverWhite(src.At(bounds.Min.X+x1, bounds.Min.Y+y1))

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			r := uint8(clampByte(r00*w00 + r10*w10 + r01*w01 + r11*w11))
			g := uint8(clampByte(g00*w00 + g10*w10 + g01*w01 + g11*w11))
			b := uint8(clampByte(b00*w00 + b10*w10 + b01*w01 + b11*w11))
			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return dst
}

func sampleRGBOverWhite(c color.Color) (float64, float64, float64) {
	r16, g16, b16, a16 := c.RGBA()
	if a16 == 0xffff {
		return float64(r16 >> 8), float64(g16 >> 8), float64(b16 >> 8)
	}
	// color.Color.RGBA returns alpha-premultiplied 16-bit values.
	invAlpha := float64(0xffff-a16) / 257.0
	return float64(r16)/257.0 + invAlpha, float64(g16)/257.0 + invAlpha, float64(b16)/257.0 + invAlpha
}

func clampByte(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v + 0.5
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
