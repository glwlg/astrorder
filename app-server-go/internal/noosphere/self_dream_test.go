package noosphere

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

func TestSelfDreamGeneratesImageServesPrivatelyAndForgetsCleanly(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/test.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	h.repo.now = func() time.Time { return time.Date(2026, 12, 24, 9, 0, 0, 0, time.Local) }

	// Valid minimal PNG header + IHDR (> 16 bytes)
	samplePNG := []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde,
	}

	var receivedImagePrompt string
	var geminiImageCalls int

	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, ":generateContent") {
			geminiImageCalls++
			var req struct {
				Contents []struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"contents"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.Contents) > 0 && len(req.Contents[0].Parts) > 0 {
				receivedImagePrompt = req.Contents[0].Parts[0].Text
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{{
					"content": map[string]any{
						"parts": []map[string]any{{
							"inlineData": map[string]any{
								"mimeType": "image/png",
								"data":     base64.StdEncoding.EncodeToString(samplePNG),
							},
						}},
					},
				}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer imgSrv.Close()

	// Configure Gemini image provider pointing at test server.
	cfg := aiprovider.Config{
		Providers: []aiprovider.Provider{{
			ID:       "prv_gemini_img",
			Name:     "Gemini Image",
			Protocol: llmcompat.ProtocolGemini,
			BaseURL:  imgSrv.URL + "/v1beta",
			APIKey:   "gem-key",
			Enabled:  true,
			Models:   []string{"gemini-3.1-flash-image"},
		}},
	}
	if _, err := aiprovider.SaveConfig(ctx, st, cfg); err != nil {
		t.Fatalf("save provider config: %v", err)
	}

	// Setup native agent runner
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "ssh-agy-1", "kind": "antigravity-ssh", "name": "Antigravity · WSL",
		"status": "ready", "capabilities": map[string]any{}, "control_state": "owned",
		"updated_at": h.repo.now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	// Native agent twin brain returning a Type-C poetic surreal dream JSON.
	h.SetSelfNativeAgent(func(_ context.Context, _ SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
		reply := `{
			"title": "云海里的旧铜罗盘",
			"scene": "昨晚梦到自己站在雾气弥漫的玻璃阁楼里，桌上摆着一只会自己倒转指针的旧铜罗盘，窗外漂浮着没拆封的纸鹤。",
			"whisper": "醒来想想，也许是在提醒自己有些悬而未决的小事该主动收口了。",
			"image_prompt": "Minimalist ink and watercolor painting of a floating glass attic above morning mist, brass compass on wooden desk, server 10.0.0.12",
			"seeds": ["近期悬而未决的整理", "旧想法回响"],
			"topic_idea": "梳理最近悬而未决的小事"
		}`
		return SelfNativeTurnResult{SessionID: "drm-sess-1", Content: reply}, nil
	}, nil)

	if _, err := h.repo.Capture(ctx, CaptureRequest{
		RealmID: "realm_work",
		Kind:    "milestone",
		Title:   "近期中台架构摸底",
		Content: "需要在月底前收口数据中台与管理平台的对接边界。",
	}); err != nil {
		t.Fatalf("seed memory: %v", err)
	}

	rev0 := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev0, Realms: []string{}}); err != nil {
		t.Fatalf("init self: %v", err)
	}
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatalf("load self: %v", err)
	}
	gov := store.DefaultProjectGovernanceConfig()
	gov.SelfHostedModels = []string{"gemini-4-neon-xhigh"}
	if _, err := st.SaveProjectGovernance(ctx, gov); err != nil {
		t.Fatalf("save governance: %v", err)
	}
	s.Realms = []string{"realm_work"}
	s.attention.AgentID = "ssh-agy-1"
	s.attention.AgentModel = "gemini-4-neon-xhigh"
	s.attention.Enabled = true
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatalf("save self: %v", err)
	}

	if err := h.runStandaloneDream(ctx, &s, h.repo.now()); err != nil {
		t.Fatalf("runStandaloneDream: %v", err)
	}

	if geminiImageCalls != 1 {
		t.Fatalf("expected 1 gemini image generation call, got %d", geminiImageCalls)
	}
	if strings.Contains(receivedImagePrompt, "10.0.0.12") {
		t.Fatalf("expected IP scrubbed from external dream image prompt, got: %q", receivedImagePrompt)
	}

	reloaded, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatalf("reload self: %v", err)
	}
	if len(reloaded.attention.SleepState.Dreams) != 1 {
		t.Fatalf("expected 1 saved dream, got %d", len(reloaded.attention.SleepState.Dreams))
	}
	drm := reloaded.attention.SleepState.Dreams[0]
	if drm.Title != "云海里的旧铜罗盘" || drm.ImageStatus != "ready" || drm.ImageURL == "" {
		t.Fatalf("unexpected saved dream: %+v", drm)
	}

	// Serve private dream image over HTTP
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, drm.ImageURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 serving dream image, got %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("expected Content-Type image/png, got %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", cc)
	}

	// Path traversal must be rejected
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, BasePath+"/self/dreams/../secret/image", nil))
	if badRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for traversal dream image path, got %d", badRec.Code)
	}

	// Mindstream exposes latest_dream within 48h, and dream_dismiss via flow=1 marks it read without deleting
	flow := reloaded.mindstream("", h.repo.now().Unix())
	if flow["latest_dream"] == nil {
		t.Fatalf("expected latest_dream exposed in mindstream")
	}
	flowDisBody := `{"action":"dream_dismiss","dream_id":"` + drm.ID + `","revision":` + strconv.Itoa(reloaded.Revision) + `}`
	recFlowDis := httptest.NewRecorder()
	h.ServeHTTP(recFlowDis, httptest.NewRequest(http.MethodPatch, BasePath+"/self?flow=1", strings.NewReader(flowDisBody)))
	if recFlowDis.Code != http.StatusOK {
		t.Fatalf("expected 200 on flow=1 dream_dismiss, got %d: %s", recFlowDis.Code, recFlowDis.Body.String())
	}
	afterDis, _ := h.repo.loadSelf(ctx)
	if afterDis.mindstream("", h.repo.now().Unix())["latest_dream"] != nil {
		t.Fatalf("expected dismissed dream hidden from mindstream banner")
	}
	if len(afterDis.attention.SleepState.Dreams) != 1 {
		t.Fatalf("expected dismissed dream preserved in gallery")
	}

	// Keep dream as topic in mindstream
	revKeep := afterDis.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "dream_keep", DreamID: drm.ID, Revision: &revKeep}); err != nil {
		t.Fatalf("dream_keep: %v", err)
	}
	afterKeep, _ := h.repo.loadSelf(ctx)
	if !afterKeep.attention.SleepState.Dreams[0].KeptAsTopic {
		t.Fatalf("expected dream marked kept_as_topic=true")
	}
	if len(afterKeep.attention.Topics) == 0 {
		t.Fatalf("expected dream_keep to add a Mindstream topic")
	}

	// Forget dream removes it and deletes its image file
	revForget := afterKeep.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "dream_forget", DreamID: drm.ID, Revision: &revForget}); err != nil {
		t.Fatalf("dream_forget: %v", err)
	}
	recGone := httptest.NewRecorder()
	h.ServeHTTP(recGone, httptest.NewRequest(http.MethodGet, drm.ImageURL, nil))
	if recGone.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after forgetting dream, got %d", recGone.Code)
	}
}
