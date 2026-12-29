package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"time"
)

// ClipboardPayload represents text or an image read from the native OS clipboard
// so users can forward research notes or generated images from Web AI pages
// directly into an active Astrorder working Agent session.
type ClipboardPayload struct {
	Kind         string   `json:"kind"` // "text" | "image" | "files" | "empty"
	Text         string   `json:"text,omitempty"`
	ImageDataURL string   `json:"imageDataUrl,omitempty"`
	MimeType     string   `json:"mimeType,omitempty"`
	FileName     string   `json:"fileName,omitempty"`
	Files        []string `json:"files,omitempty"`
}

const (
	maxClipboardImageDim   = 8192
	maxClipboardImageBytes = 64 * 1024 * 1024
)

// decodeDIBToPNG decodes a Windows CF_DIB / CF_DIBV5 byte buffer (24-bit BGR or
// 32-bit BGRA/BGRX) into a standard PNG byte slice.
func decodeDIBToPNG(dib []byte) ([]byte, error) {
	if len(dib) < 40 {
		return nil, errors.New("clipboard image header is too short")
	}
	headerSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	if headerSize < 40 || headerSize > len(dib) {
		return nil, fmt.Errorf("invalid DIB header size: %d", headerSize)
	}
	width := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	heightRaw := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	topDown := heightRaw < 0
	height := heightRaw
	if height < 0 {
		height = -height
	}
	if width <= 0 || height <= 0 || width > maxClipboardImageDim || height > maxClipboardImageDim {
		return nil, fmt.Errorf("unsupported DIB dimensions: %dx%d", width, height)
	}
	bitCount := int(binary.LittleEndian.Uint16(dib[14:16]))
	if bitCount != 24 && bitCount != 32 {
		return nil, fmt.Errorf("unsupported DIB bit depth: %d", bitCount)
	}
	compression := binary.LittleEndian.Uint32(dib[16:20])
	if compression != 0 && compression != 3 {
		return nil, fmt.Errorf("unsupported DIB compression: %d", compression)
	}
	clrUsed := int(binary.LittleEndian.Uint32(dib[32:36]))

	pixelOffset := headerSize
	if headerSize == 40 && compression == 3 {
		pixelOffset += 12 // 3 DWORD bitfield masks follow BITMAPINFOHEADER
	}
	if clrUsed > 0 {
		pixelOffset += clrUsed * 4
	}

	rowStride := ((width*bitCount + 31) / 32) * 4
	needed := pixelOffset + rowStride*height
	if needed > len(dib) || needed > maxClipboardImageBytes {
		return nil, fmt.Errorf("DIB pixel buffer truncated: need %d, have %d", needed, len(dib))
	}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	hasNonZeroAlpha := false
	if bitCount == 32 {
		for row := 0; row < height; row++ {
			rowStart := pixelOffset + row*rowStride
			for x := 0; x < width; x++ {
				if dib[rowStart+x*4+3] != 0 {
					hasNonZeroAlpha = true
					break
				}
			}
			if hasNonZeroAlpha {
				break
			}
		}
	}

	for row := 0; row < height; row++ {
		dstY := height - 1 - row
		if topDown {
			dstY = row
		}
		srcRow := pixelOffset + row*rowStride
		dstRow := dstY * img.Stride
		if bitCount == 32 {
			for x := 0; x < width; x++ {
				s := srcRow + x*4
				d := dstRow + x*4
				img.Pix[d] = dib[s+2]   // R
				img.Pix[d+1] = dib[s+1] // G
				img.Pix[d+2] = dib[s]   // B
				if hasNonZeroAlpha {
					img.Pix[d+3] = dib[s+3]
				} else {
					img.Pix[d+3] = 255
				}
			}
		} else {
			for x := 0; x < width; x++ {
				s := srcRow + x*3
				d := dstRow + x*4
				img.Pix[d] = dib[s+2]   // R
				img.Pix[d+1] = dib[s+1] // G
				img.Pix[d+2] = dib[s]   // B
				img.Pix[d+3] = 255
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func imageClipboardPayload(pngBytes []byte) ClipboardPayload {
	return ClipboardPayload{
		Kind:         "image",
		ImageDataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
		MimeType:     "image/png",
		FileName:     fmt.Sprintf("web-ai-%s.png", time.Now().Format("20060102-150405")),
	}
}
