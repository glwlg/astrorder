package desktopcontrol

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/store"
)

type stubVisionDriver struct {
	imgB64 string
}

func (d *stubVisionDriver) Platform() string    { return "windows" }
func (d *stubVisionDriver) BackendName() string { return "windows-mcp" }
func (d *stubVisionDriver) Info(context.Context) DriverInfo {
	return DriverInfo{Platform: "windows", Backend: "windows-mcp", Supported: true, Running: true}
}
func (d *stubVisionDriver) Invoke(_ context.Context, action string, _ map[string]any) (*CallResult, error) {
	return &CallResult{
		Platform: "windows",
		Backend:  "windows-mcp",
		Action:   action,
		Images:   []ImageBlock{{MimeType: "image/png", DataBase64: d.imgB64}},
	}, nil
}
func (d *stubVisionDriver) TestConnection(context.Context, *Config) (DriverInfo, string, error) {
	return d.Info(context.Background()), "ok", nil
}
func (d *stubVisionDriver) Close(context.Context) error { return nil }

func tinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 60, G: 110, B: 190, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestScreenshotVisualGuardAndVisualCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Questions map[string]any `json:"questions"`
			Images    []string       `json:"images"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Images) == 0 {
			http.Error(w, "missing images", http.StatusBadRequest)
			return
		}
		answers := map[string]any{}
		if body.Questions["blocker"] != nil {
			answers["blocker"] = map[string]any{"choice": "permission_or_uac_dialog", "confidence": 0.94}
			answers["page_state"] = map[string]any{"choice": "blocked", "confidence": 0.92}
			answers["requires_human_handoff"] = map[string]any{"choice": "yes", "confidence": 0.97}
		} else if body.Questions["layout_integrity"] != nil {
			answers["overall_status"] = map[string]any{"choice": "pass", "confidence": 0.95}
			answers["layout_integrity"] = map[string]any{"choice": "clean", "confidence": 0.96}
			answers["text_readability"] = map[string]any{"choice": "crisp_and_complete", "confidence": 0.95}
			answers["contrast_and_theme"] = map[string]any{"choice": "good_contrast", "confidence": 0.94}
			answers["render_completeness"] = map[string]any{"choice": "complete", "confidence": 0.96}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "dc.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:        "official",
		CustomURL:   srv.URL,
		CustomModel: "google/gemini-decision-1",
	}, false)
	_ = st.SetPreference(ctx, "services:jev_api_key", "k", false)

	pngBytes := tinyPNGBytes(t)
	svc := NewService(Options{
		ReadConfig: func(context.Context) (map[string]any, error) {
			return map[string]any{"mode": ModeReadOnly}, nil
		},
		Driver:     &stubVisionDriver{imgB64: base64.StdEncoding.EncodeToString(pngBytes)},
		Store:      st,
		HTTPClient: srv.Client(),
	})

	// 1. screenshot automatically attaches VisualGuard (allowed in read_only mode).
	rawRes, err := svc.InvokeCapability(ctx, "screenshot", map[string]any{})
	if err != nil {
		t.Fatalf("screenshot failed: %v", err)
	}
	res, ok := rawRes.(*CallResult)
	if !ok || res.VisualGuard == nil {
		t.Fatalf("expected CallResult with VisualGuard, got %#v", rawRes)
	}
	if res.VisualGuard.Blocker != "permission_or_uac_dialog" || !res.VisualGuard.RequiresHumanHandoff {
		t.Fatalf("unexpected visual guard: %+v", res.VisualGuard)
	}

	// 2. visual_check works on local image_path even in read_only mode.
	imgPath := filepath.Join(t.TempDir(), "screen.png")
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	vcRaw, err := svc.InvokeCapability(ctx, "visual_check", map[string]any{
		"image_path":    imgPath,
		"context":       "Desktop settings window",
		"viewport_hint": "1440x900 light",
	})
	if err != nil {
		t.Fatalf("visual_check failed: %v", err)
	}
	vcMap, _ := vcRaw.(map[string]any)
	verdict, _ := vcMap["visual_check"].(*decision.UIVisualCheckVerdict)
	if verdict == nil || !verdict.Passed || verdict.Verdict != "pass" {
		t.Fatalf("expected passing UIVisualCheckVerdict, got %#v", vcMap)
	}
}

func TestDesktopControlVisualCheckGracefulSkipWhenUnconfigured(t *testing.T) {
	t.Setenv("JEV_API_KEY", "")
	t.Setenv("TYPESAFE_API_KEY", "")
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "no-jev.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	imgPath := filepath.Join(t.TempDir(), "screen.png")
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}

	svc := NewService(Options{
		Store:  st,
		Driver: &stubVisionDriver{imgB64: base64.StdEncoding.EncodeToString(pngBytes)},
	})
	vcRaw, err := svc.InvokeCapability(ctx, "visual_check", map[string]any{
		"image_path": imgPath,
		"context":    "Desktop settings window",
	})
	if err != nil {
		t.Fatalf("expected graceful skip without error, got: %v", err)
	}
	vcMap, _ := vcRaw.(map[string]any)
	if vcMap["ok"] != true || vcMap["skipped"] != true || vcMap["skip_reason"] != "decision_model_unconfigured" {
		t.Fatalf("unexpected skipped payload: %#v", vcMap)
	}
}
