package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"astrorder.dev/app-server/internal/auth"
)

type allowAllBrowserAuth struct{}

func (allowAllBrowserAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

func TestBrowserVisualCheckHTTPRoute(t *testing.T) {
	if !Matches(http.MethodPost, "/api/v1/browser/visual-check") {
		t.Fatal("expected Matches to accept POST /api/v1/browser/visual-check")
	}

	var seenImages []VisualCheckImage
	var seenCtx, seenViewport string

	h, err := NewHandler(Options{
		Authorizer: allowAllBrowserAuth{},
		NoAutoExec: true,
		VisualCheck: func(_ context.Context, images []VisualCheckImage, contextHint, viewportHint string) (any, error) {
			seenImages = images
			seenCtx = contextHint
			seenViewport = viewportHint
			return map[string]any{"verdict": "pass", "passed": true}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	body, _ := json.Marshal(map[string]any{
		"image_paths":   []string{"/tmp/screen1.png", "/tmp/screen2.png"},
		"context":       "Modal spacing check",
		"viewport_hint": "desktop 1440x900",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/browser/visual-check", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(seenImages) != 2 || seenCtx != "Modal spacing check" || seenViewport != "desktop 1440x900" {
		t.Fatalf("unexpected callback args: images=%#v ctx=%q vp=%q", seenImages, seenCtx, seenViewport)
	}
}

func TestBrowserVisualCheckGracefulSkipWhenUnconfigured(t *testing.T) {
	h, err := NewHandler(Options{
		Authorizer: allowAllBrowserAuth{},
		NoAutoExec: true,
		VisualCheck: func(_ context.Context, _ []VisualCheckImage, _, _ string) (any, error) {
			return nil, ErrVisualCheckUnavailable
		},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	res, err := h.(*Handler).Invoke(context.Background(), "browser.visual_check", map[string]any{
		"image_path": "/tmp/screen1.png",
		"context":    "Modal spacing check",
	})
	if err != nil {
		t.Fatalf("expected graceful skip without error, got: %v", err)
	}
	out, _ := res.(map[string]any)
	if out["ok"] != true || out["skipped"] != true || out["skip_reason"] != "decision_model_unconfigured" {
		t.Fatalf("unexpected skipped payload: %#v", out)
	}
}
