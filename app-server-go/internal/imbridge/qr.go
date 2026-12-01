package imbridge

import (
	"encoding/base64"
	"fmt"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	defaultQRSize = 512
	minQRSize     = 256
	maxQRSize     = 1024
)

// EncodeQRPNG encodes content into a high-contrast PNG QR code suitable for direct scanning inside WeChat/DingTalk/Telegram.
func EncodeQRPNG(content string, size int) ([]byte, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: qr content is required", ErrInvalid)
	}
	if size <= 0 {
		size = defaultQRSize
	}
	if size < minQRSize {
		size = minQRSize
	}
	if size > maxQRSize {
		size = maxQRSize
	}
	qr, err := qrcode.New(trimmed, qrcode.Medium)
	if err != nil {
		return nil, fmt.Errorf("generate qr code: %w", err)
	}
	qr.DisableBorder = false
	pngBytes, err := qr.PNG(size)
	if err != nil {
		return nil, fmt.Errorf("encode qr png: %w", err)
	}
	return pngBytes, nil
}

// EncodeQRDataURL encodes content into a browser-renderable data:image/png;base64 URL.
func EncodeQRDataURL(content string, size int) (string, error) {
	pngBytes, err := EncodeQRPNG(content, size)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}
