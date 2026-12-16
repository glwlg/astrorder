package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/image/bmp"
)

func TestPreviewImageValidation(t *testing.T) {
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
	if _, err := decodePreview(data); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://evil.test/a.png", "data:text/html;base64,PHNjcmlwdD4=", "data:image/png;base64,bad"} {
		if _, err := decodePreview(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestPreviewWebPAndBMPDecoding(t *testing.T) {
	// 1. Minimal 1x1 lossless WebP (VP8L)
	const tinyWebPLosslessB64 = "UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA="
	img, err := decodePreview("data:image/webp;base64," + tinyWebPLosslessB64)
	if err != nil {
		t.Fatalf("static lossless webp failed: %v", err)
	}
	if img.Bounds().Dx() != 1 || img.Bounds().Dy() != 1 {
		t.Fatalf("unexpected static webp bounds: %v", img.Bounds())
	}

	// 2. Synthetic animated WebP (VP8X animation bit + ANIM + ANMF wrapping VP8L frame)
	losslessRaw, err := base64.StdEncoding.DecodeString(tinyWebPLosslessB64)
	if err != nil {
		t.Fatal(err)
	}
	// Strip 12-byte RIFF+size+WEBP header to get the inner VP8L chunk
	vp8lChunk := losslessRaw[12:]
	var anmf bytes.Buffer
	anmf.Write(make([]byte, 16)) // x=0, y=0, w-1=0, h-1=0, dur=0, flags=0
	anmf.Write(vp8lChunk)

	var animWebP bytes.Buffer
	animWebP.WriteString("RIFF")
	animWebP.Write(make([]byte, 4))
	animWebP.WriteString("WEBP")
	// VP8X chunk (10 bytes): flags = animationBit (1<<1), canvas 1x1 (0,0)
	animWebP.WriteString("VP8X")
	_ = binary.Write(&animWebP, binary.LittleEndian, uint32(10))
	vp8xPayload := [10]byte{1 << 1}
	animWebP.Write(vp8xPayload[:])
	// ANIM chunk (6 bytes)
	animWebP.WriteString("ANIM")
	_ = binary.Write(&animWebP, binary.LittleEndian, uint32(6))
	animWebP.Write(make([]byte, 6))
	// ANMF chunk
	animWebP.WriteString("ANMF")
	_ = binary.Write(&animWebP, binary.LittleEndian, uint32(anmf.Len()))
	animWebP.Write(anmf.Bytes())
	if animWebP.Len()%2 != 0 {
		animWebP.WriteByte(0)
	}
	animBytes := animWebP.Bytes()
	binary.LittleEndian.PutUint32(animBytes[4:8], uint32(len(animBytes)-8))

	animImg, err := decodePreview("data:image/webp;base64," + base64.StdEncoding.EncodeToString(animBytes))
	if err != nil {
		t.Fatalf("animated webp failed: %v", err)
	}
	if animImg.Bounds().Dx() != 1 || animImg.Bounds().Dy() != 1 {
		t.Fatalf("unexpected animated webp bounds: %v", animImg.Bounds())
	}

	// 3. BMP support
	var bmpBuf bytes.Buffer
	if err := bmp.Encode(&bmpBuf, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	bmpImg, err := decodePreview("data:image/bmp;base64," + base64.StdEncoding.EncodeToString(bmpBuf.Bytes()))
	if err != nil {
		t.Fatalf("bmp failed: %v", err)
	}
	if bmpImg.Bounds().Dx() != 3 || bmpImg.Bounds().Dy() != 2 {
		t.Fatalf("unexpected bmp bounds: %v", bmpImg.Bounds())
	}

	// 4. Real static + animated repo WebP assets (when present in checkout)
	for _, rel := range []string{
		filepath.Join("..", "frontend", "public", "ui-icons", "accounts.webp"),
		filepath.Join("..", "frontend", "public", "studio-robots", "default", "idle.webp"),
	} {
		raw, readErr := os.ReadFile(rel)
		if readErr != nil {
			continue
		}
		got, decErr := decodePreview("data:image/webp;base64," + base64.StdEncoding.EncodeToString(raw))
		if decErr != nil {
			t.Fatalf("real webp %s failed: %v", rel, decErr)
		}
		if got.Bounds().Dx() <= 0 || got.Bounds().Dy() <= 0 {
			t.Fatalf("real webp %s empty bounds: %v", rel, got.Bounds())
		}
	}

	// 5. Corrupted WebP must still be rejected
	if _, err := decodePreview("data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte("RIFF\x0c\x00\x00\x00WEBPBAD!"))); err == nil {
		t.Fatal("expected corrupted webp to fail")
	}
}
func TestPreviewCannotCallDesktopCapabilities(t *testing.T) {
	d := &DesktopService{shell: &ShellService{}}
	ctx := context.WithValue(context.Background(), application.WindowKey, &application.WebviewWindow{})
	if _, err := d.Run(ctx, "daemon", "stop"); err == nil {
		t.Fatal("unauthorized window may stop daemon")
	}
	if _, err := (&PreviewService{}).Data(context.Background()); err == nil {
		t.Fatal("windowless preview access accepted")
	}
	var nilPreview *PreviewService
	if nilPreview.isVisible() || (&PreviewService{}).isVisible() {
		t.Fatal("closed preview reported visible")
	}
	nilPreview.focusIfVisible()
	(&PreviewService{}).focusIfVisible()
	attachPreviewOwnerPlatform(nil, nil)
}
func TestKernelStartupOrderAndFailure(t *testing.T) {
	for _, fail := range []string{"", "daemon", "app"} {
		var calls []string
		err := startKernels(context.Background(), func(_ context.Context, target, action string, confirm bool) (map[string]any, error) {
			calls = append(calls, target)
			if action != "start" || confirm {
				t.Fatal("startup requested destructive action")
			}
			if target == fail {
				return nil, errors.New("fixture failure")
			}
			return map[string]any{"ok": true, "state": "running"}, nil
		})
		if (err != nil) != (fail != "") {
			t.Fatalf("failure=%s err=%v", fail, err)
		}
		if calls[0] != "daemon" || (fail == "daemon" && len(calls) != 1) || (fail != "daemon" && len(calls) != 2) {
			t.Fatalf("wrong startup order %v", calls)
		}
	}
}
