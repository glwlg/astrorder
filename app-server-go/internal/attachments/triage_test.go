package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/store"
)

type safeEventRecorder struct {
	mu     sync.Mutex
	events []string
	data   []map[string]any
}

func (r *safeEventRecorder) Publish(_ context.Context, name string, payload map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, name)
	r.data = append(r.data, payload)
	return nil
}

func (r *safeEventRecorder) hasEvent(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range r.events {
		if ev == name {
			return true
		}
	}
	return false
}

func makeTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 180, G: 40, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestAttachmentAsyncImageTriageAndTagEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Images []string `json:"images"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Images) != 1 {
			http.Error(w, "missing image", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"category":                 map[string]any{"choice": "error_log", "confidence": 0.96},
				"privacy_risk":             map[string]any{"choice": "clear_secret", "confidence": 0.91},
				"needs_code_or_ops_action": map[string]any{"choice": "yes", "confidence": 0.94},
			},
		})
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "att.db"))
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

	rec := &safeEventRecorder{}
	rawHandler, err := NewHandler(Options{
		Authorizer:    allowBrowser{},
		Store:         st,
		DecisionStore: st,
		HTTPClient:    srv.Client(),
		Publisher:     rec,
		Root:          t.TempDir(),
		MaxSize:       2 << 20,
		AllowedTypes:  []string{"image/png"},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	h := rawHandler.(*Handler)

	saved, err := h.SaveBytes(ctx, "crash.png", "image/png", makeTestPNG(t))
	if err != nil {
		t.Fatalf("SaveBytes: %v", err)
	}
	id, _ := saved["id"].(string)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := h.GetTag(id); ok && rec.hasEvent("attachment.tagged") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Verify GET /api/v1/attachments/{id}/tags
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+id+"/tags", nil)
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET tag status=%d body=%s", w.Code, w.Body.String())
	}
	var oneResp struct {
		ID     string              `json:"id"`
		Tagged bool                `json:"tagged"`
		Tag    AttachmentTagRecord `json:"tag"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &oneResp); err != nil {
		t.Fatalf("decode oneResp: %v", err)
	}
	if !oneResp.Tagged || oneResp.Tag.Category != "error_log" || !oneResp.Tag.HasClearSecret {
		t.Fatalf("unexpected tag response: %+v", oneResp)
	}

	// Verify GET /api/v1/attachments/tags?category=error_log&secret_only=1
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/tags?category=error_log&secret_only=1", nil)
	h.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("GET tags list status=%d body=%s", w2.Code, w2.Body.String())
	}
	var listResp struct {
		Count int                   `json:"count"`
		Items []AttachmentTagRecord `json:"items"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode listResp: %v", err)
	}
	if listResp.Count != 1 || listResp.Items[0].AttachmentID != id {
		t.Fatalf("unexpected tags list: %+v", listResp)
	}
}
