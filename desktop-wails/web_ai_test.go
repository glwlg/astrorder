package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateWebAISlot(t *testing.T) {
	for _, valid := range []string{"chatgpt", "gemini", "grok", "notebooklm", "custom_ai-1"} {
		got, err := validateWebAISlot(valid)
		if err != nil || got != valid {
			t.Fatalf("validateWebAISlot(%q) = (%q, %v), want (%q, nil)", valid, got, err, valid)
		}
	}
	for _, invalid := range []string{"", "   ", "../evil", "a b", "slot/1", "x;rm"} {
		if _, err := validateWebAISlot(invalid); err == nil {
			t.Fatalf("validateWebAISlot(%q) unexpectedly succeeded", invalid)
		}
	}
}

func TestDecodeDIBToPNG32BitOpaqueAndAlpha(t *testing.T) {
	buildDIB := func(alpha byte) []byte {
		const w, h = 2, 2
		buf := make([]byte, 40+w*h*4)
		binary.LittleEndian.PutUint32(buf[0:4], 40)
		binary.LittleEndian.PutUint32(buf[4:8], uint32(w))
		binary.LittleEndian.PutUint32(buf[8:12], uint32(h)) // bottom-up
		binary.LittleEndian.PutUint16(buf[12:14], 1)
		binary.LittleEndian.PutUint16(buf[14:16], 32)
		binary.LittleEndian.PutUint32(buf[16:20], 0) // BI_RGB
		// Bottom row (dst y=1): pixel (0,1) = blue (B=255,G=0,R=0)
		buf[40] = 255
		buf[43] = alpha
		// Top row (dst y=0): pixel (0,0) = red (B=0,G=0,R=220)
		buf[40+8+2] = 220
		buf[40+8+3] = alpha
		return buf
	}

	// All-zero alpha BGRX should decode as opaque (a=255).
	pngBytes, err := decodeDIBToPNG(buildDIB(0))
	if err != nil {
		t.Fatalf("decodeDIBToPNG(BGRX) failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if img.Bounds().Dx() != 2 || img.Bounds().Dy() != 2 {
		t.Fatalf("unexpected PNG size: %v", img.Bounds())
	}
	r, _, _, a := img.At(0, 0).RGBA()
	if r>>8 != 220 || a>>8 != 255 {
		t.Fatalf("top-left pixel mismatch: r=%d a=%d", r>>8, a>>8)
	}

	// Non-zero alpha should be preserved.
	pngAlpha, err := decodeDIBToPNG(buildDIB(128))
	if err != nil {
		t.Fatalf("decodeDIBToPNG(BGRA) failed: %v", err)
	}
	imgAlpha, err := png.Decode(bytes.NewReader(pngAlpha))
	if err != nil {
		t.Fatalf("png.Decode(BGRA) failed: %v", err)
	}
	_, _, _, a2 := imgAlpha.At(0, 0).RGBA()
	if a2>>8 != 128 {
		t.Fatalf("expected alpha 128, got %d", a2>>8)
	}
}

func TestStatisticsBoundsEqual(t *testing.T) {
	a := StatisticsBounds{
		X: 480.2, Y: 72.1, Width: 640.4, Height: 780.0, Scale: 1.5,
		Cutouts: []StatisticsCutout{{X: 500, Y: 80, Width: 200, Height: 120, Radius: 8}},
	}
	b := cloneStatisticsBounds(a)
	if !statisticsBoundsEqual(a, b) {
		t.Fatal("cloned bounds should be equal")
	}
	b.Cutouts[0].Width = 210
	if statisticsBoundsEqual(a, b) {
		t.Fatal("mutated cutout should not be equal")
	}
	if a.Cutouts[0].Width != 200 {
		t.Fatal("cloneStatisticsBounds must not share cutout slice backing array")
	}
}

func TestParseWebAIInboundMessageValidation(t *testing.T) {
	msg, ok := parseWebAIInboundMessage(`{"type":"astrorder:webai-action","action":"quote","text":"  ChatGPT 结论  "}`)
	if !ok || msg.Action != "quote" || msg.Text != "ChatGPT 结论" {
		t.Fatalf("unexpected parse result: %+v ok=%v", msg, ok)
	}
	ctxMsg, ok := parseWebAIInboundMessage(`{"type":"astrorder:webai-context","action":"forward","text":"hello","targetAgentId":"codex","targetSessionId":"s2","targetTitle":"后端重构"}`)
	if !ok || ctxMsg.Type != "astrorder:webai-context" || ctxMsg.Action != "forward" || ctxMsg.TargetSessionID != "s2" {
		t.Fatalf("unexpected context parse result: %+v ok=%v", ctxMsg, ok)
	}
	navMsg, ok := parseWebAIInboundMessage(`{"type":"astrorder:webai-nav","loading":true,"canGoBack":true,"canGoForward":false}`)
	if !ok || navMsg.Type != "astrorder:webai-nav" || !navMsg.Loading || !navMsg.CanGoBack {
		t.Fatalf("unexpected nav parse result: %+v ok=%v", navMsg, ok)
	}
	for _, invalid := range []string{
		`not json`,
		`{"type":"other","action":"quote","text":"x"}`,
		`{"type":"astrorder:webai-action","action":"exec_shell","text":"rm -rf"}`,
		`{"type":"astrorder:webai-action","action":"image","imageDataUrl":"javascript:alert(1)"}`,
	} {
		if _, ok := parseWebAIInboundMessage(invalid); ok {
			t.Fatalf("expected invalid payload to be rejected: %s", invalid)
		}
	}
}

func TestWebAIPreloadScriptIsTrustedTypesSafe(t *testing.T) {
	if strings.Contains(webAIPreloadScript, "innerHTML") || strings.Contains(webAIPreloadScript, "outerHTML") {
		t.Fatal("webAIPreloadScript must avoid innerHTML/outerHTML for Gemini & NotebookLM Trusted Types compatibility")
	}
	for _, sym := range []string{"__astrorderDispatchNativeAction", "__astrorderInjectPrompt", "extractSelectionMarkdown", "isHiddenLiveElement", "data-astrorder-skip"} {
		if !strings.Contains(webAIPreloadScript, sym) {
			t.Fatalf("webAIPreloadScript must expose %s", sym)
		}
	}
}

func TestFetchWebAIImageAsDataURL(t *testing.T) {
	// 1x1 PNG
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/not-img" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("hello"))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	dataURL, mimeType, fileName, ok := fetchWebAIImageAsDataURL(context.Background(), srv.URL+"/gen.png")
	if !ok || mimeType != "image/png" || fileName != "gen.png" || !strings.HasPrefix(dataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected image fetch result: ok=%v mime=%q file=%q", ok, mimeType, fileName)
	}
	if _, _, _, ok := fetchWebAIImageAsDataURL(context.Background(), srv.URL+"/not-img"); ok {
		t.Fatal("expected non-image response to be rejected")
	}
	if _, _, _, ok := fetchWebAIImageAsDataURL(context.Background(), "file:///etc/passwd"); ok {
		t.Fatal("expected non-http(s) URL to be rejected")
	}
}

func TestDesktopServiceWebAIRequiresMainWindow(t *testing.T) {
	d := &DesktopService{shell: &ShellService{webAI: &WebAIViewPool{}}}
	ctx := context.Background()
	if err := d.ShowWebAI(ctx, "gemini", "https://gemini.google.com/app", StatisticsBounds{}, false); err == nil {
		t.Fatal("ShowWebAI succeeded without main window caller")
	}
	if err := d.HideWebAI(ctx, ""); err == nil {
		t.Fatal("HideWebAI succeeded without main window caller")
	}
	if _, err := d.ReadClipboard(ctx); err == nil {
		t.Fatal("ReadClipboard succeeded without main window caller")
	}
}
