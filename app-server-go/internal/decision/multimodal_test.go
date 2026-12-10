package decision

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
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/store"
)

func makeSolidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func setupTestDecisionStore(t *testing.T, serverURL string) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "decision.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:        "official",
		CustomURL:   serverURL,
		CustomModel: "google/gemini-decision-1",
	}, false); err != nil {
		t.Fatalf("save jev config: %v", err)
	}
	if err := st.SetPreference(ctx, "services:jev_api_key", "test-key", false); err != nil {
		t.Fatalf("save jev key: %v", err)
	}
	return st
}

func TestPrepareImageSmallAndOversizedDownscale(t *testing.T) {
	small := makeSolidPNG(t, 64, 64, color.RGBA{R: 220, G: 30, B: 30, A: 255})
	prep, err := PrepareImage(ImageInput{MediaType: "image/png", Data: small})
	if err != nil {
		t.Fatalf("PrepareImage small: %v", err)
	}
	if !strings.HasPrefix(prep.DataURI, "data:image/png;base64,") {
		t.Fatalf("expected png data URI, got prefix %q", prep.DataURI[:minInt(32, len(prep.DataURI))])
	}
	if len(prep.SHA16) != 16 {
		t.Fatalf("expected 16-char sha16, got %q", prep.SHA16)
	}

	// Oversized 2400x1200 PNG must downscale to <= 1280px and convert to JPEG.
	large := makeSolidPNG(t, 2400, 1200, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	prepLarge, err := PrepareImage(ImageInput{Data: large})
	if err != nil {
		t.Fatalf("PrepareImage large: %v", err)
	}
	if !strings.HasPrefix(prepLarge.DataURI, "data:image/jpeg;base64,") {
		t.Fatalf("expected downscaled jpeg data URI, got %q", prepLarge.DataURI[:minInt(32, len(prepLarge.DataURI))])
	}
	comma := strings.IndexByte(prepLarge.DataURI, ',')
	decoded, err := base64.StdEncoding.DecodeString(prepLarge.DataURI[comma+1:])
	if err != nil {
		t.Fatalf("decode output jpeg: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil {
		t.Fatalf("decode jpeg config: %v", err)
	}
	if cfg.Width != 1280 || cfg.Height != 640 {
		t.Fatalf("expected 1280x640 downscale, got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestEvaluateMultimodalWireProtocolAndImageCacheKey(t *testing.T) {
	var calls atomic.Int32
	var lastHeader string
	var lastImages []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		lastHeader = r.Header.Get("TypeSafe-Danger-Zone-Images")
		var body struct {
			Model  string   `json:"model"`
			Images []string `json:"images"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		lastImages = body.Images
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"color": map[string]any{"choice": "red", "confidence": 0.99},
			},
		})
	}))
	defer srv.Close()

	st := setupTestDecisionStore(t, srv.URL)
	eng := NewEngine(16)
	redPNG := makeSolidPNG(t, 32, 32, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	bluePNG := makeSolidPNG(t, 32, 32, color.RGBA{R: 0, G: 0, B: 255, A: 255})

	req := EvalRequest{
		Feature: "test.vision",
		State:   map[string]any{"hint": "same"},
		Images:  []ImageInput{{Data: redPNG}},
		Questions: map[string]any{
			"color": map[string]any{
				"type":         "choice",
				"instructions": "Identify the solid color of the image.",
				"criteria":     map[string]string{"red": "Red", "blue": "Blue"},
			},
		},
		CacheKey:           "same-key",
		RequireSafeChannel: true,
		HTTPClient:         srv.Client(),
	}

	res1, err := eng.Evaluate(context.Background(), st, req)
	if err != nil {
		t.Fatalf("first eval failed: %v", err)
	}
	if res1.Cached || calls.Load() != 1 {
		t.Fatalf("expected 1 uncached call, got cached=%v calls=%d", res1.Cached, calls.Load())
	}
	if lastHeader != "true" {
		t.Fatalf("expected TypeSafe-Danger-Zone-Images=true header, got %q", lastHeader)
	}
	if len(lastImages) != 1 || !strings.HasPrefix(lastImages[0], "data:image/png;base64,") {
		t.Fatalf("expected top-level data URI image array, got %#v", lastImages)
	}

	// Identical image hits cache.
	res2, err := eng.Evaluate(context.Background(), st, req)
	if err != nil {
		t.Fatalf("second eval failed: %v", err)
	}
	if !res2.Cached || calls.Load() != 1 {
		t.Fatalf("expected cache hit for identical image, got cached=%v calls=%d", res2.Cached, calls.Load())
	}

	// Different image bytes with the SAME CacheKey must bust cache via SHA-256 digest!
	req.Images = []ImageInput{{Data: bluePNG}}
	res3, err := eng.Evaluate(context.Background(), st, req)
	if err != nil {
		t.Fatalf("third eval failed: %v", err)
	}
	if res3.Cached || calls.Load() != 2 {
		t.Fatalf("expected cache miss for different image, got cached=%v calls=%d", res3.Cached, calls.Load())
	}

	snap := eng.Stats()
	if snap.TotalImageCalls != 3 {
		t.Fatalf("expected TotalImageCalls=3, got %d", snap.TotalImageCalls)
	}
}

func TestAllSixVisionAndOpsEvaluators(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Questions map[string]any `json:"questions"`
			Images    []string       `json:"images"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		answers := map[string]any{}
		switch {
		case body.Questions["blocker"] != nil:
			if len(body.Images) != 1 {
				http.Error(w, "missing image", http.StatusBadRequest)
				return
			}
			answers["blocker"] = map[string]any{"choice": "captcha_or_anti_bot", "confidence": 0.96}
			answers["page_state"] = map[string]any{"choice": "blocked", "confidence": 0.94}
			answers["requires_human_handoff"] = map[string]any{"choice": "yes", "confidence": 0.98}
			answers["goal_status"] = map[string]any{"choice": "blocked", "confidence": 0.91}
		case body.Questions["layout_integrity"] != nil:
			answers["overall_status"] = map[string]any{"choice": "broken_or_unusable", "confidence": 0.91}
			answers["layout_integrity"] = map[string]any{"choice": "severe_overlap_or_crushed", "confidence": 0.93}
			answers["text_readability"] = map[string]any{"choice": "clipped_unreadable_or_garbled", "confidence": 0.88}
			answers["contrast_and_theme"] = map[string]any{"choice": "good_contrast", "confidence": 0.95}
			answers["render_completeness"] = map[string]any{"choice": "complete", "confidence": 0.92}
		case body.Questions["privacy_risk"] != nil:
			answers["category"] = map[string]any{"choice": "error_log", "confidence": 0.97}
			answers["privacy_risk"] = map[string]any{"choice": "clear_secret", "confidence": 0.92}
			answers["needs_code_or_ops_action"] = map[string]any{"choice": "yes", "confidence": 0.95}
			if body.Questions["best_bot"] != nil {
				answers["best_bot"] = map[string]any{"choice": "bot_1", "confidence": 0.91}
			}
		case body.Questions["should_notify_user"] != nil:
			answers["severity"] = map[string]any{"choice": "normal_silent", "confidence": 0.94}
			answers["should_notify_user"] = map[string]any{"choice": "no_suppress", "confidence": 0.96}
		case body.Questions["urgency"] != nil:
			answers["urgency"] = map[string]any{"choice": "drop_noise", "confidence": 0.93}
		case body.Questions["has_substantive_update"] != nil:
			answers["has_substantive_update"] = map[string]any{"choice": "no", "confidence": 0.92}
			answers["has_action_item_or_decision"] = map[string]any{"choice": "no", "confidence": 0.95}
			answers["reminder_priority"] = map[string]any{"choice": "none", "confidence": 0.97}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	}))
	defer srv.Close()

	st := setupTestDecisionStore(t, srv.URL)
	eng := NewEngine(32)
	img := ImageInput{Data: makeSolidPNG(t, 48, 48, color.RGBA{R: 40, G: 80, B: 120, A: 255})}

	// 1. Screen guard
	sg, err := EvaluateScreenGuard(context.Background(), st, ScreenGuardRequest{
		Source:       "desktop",
		Image:        img,
		Title:        "Login",
		ExpectedGoal: "Open dashboard",
		HTTPClient:   srv.Client(),
		Engine:       eng,
	})
	if err != nil {
		t.Fatalf("EvaluateScreenGuard: %v", err)
	}
	if sg.Blocker != "captcha_or_anti_bot" || !sg.RequiresHumanHandoff || sg.GoalStatus != "blocked" {
		t.Fatalf("unexpected screen guard verdict: %+v", sg)
	}

	// 2. UI Visual Check
	ui, err := EvaluateUIVisualHealth(context.Background(), st, UIVisualCheckRequest{
		Images:       []ImageInput{img},
		Context:      "SQL Batch Confirm Modal",
		ViewportHint: "desktop 1440x900",
		HTTPClient:   srv.Client(),
		Engine:       eng,
	})
	if err != nil {
		t.Fatalf("EvaluateUIVisualHealth: %v", err)
	}
	if ui.Verdict != "fail" || ui.Passed || len(ui.Issues) < 2 {
		t.Fatalf("unexpected UI visual verdict: %+v", ui)
	}

	// 3. Image Triage + Bot suggestion + Secret alert
	tr, err := EvaluateImageTriage(context.Background(), st, ImageTriageRequest{
		Source:   "im",
		Channel:  "wechat",
		FileName: "err.png",
		Images:   []ImageInput{img},
		CandidateBots: []ImageTriageBotOption{
			{ID: "bot-fin", Name: "理财助手", Description: "股票行情分析"},
			{ID: "bot-ops", Name: "运维专家", Description: "K8s 与报错日志排查"},
		},
		HTTPClient: srv.Client(),
		Engine:     eng,
	})
	if err != nil {
		t.Fatalf("EvaluateImageTriage: %v", err)
	}
	if tr.Category != "error_log" || !tr.HasClearSecret || tr.SuggestedBotID != "bot-ops" {
		t.Fatalf("unexpected image triage verdict: %+v", tr)
	}

	// 4. Patrol Outcome
	pat, err := EvaluatePatrolOutcome(context.Background(), st, PatrolDecisionRequest{
		ScheduleName:    "每日巡检",
		Output:          "检查完成，0 errors，全部服务正常",
		HeuristicStatus: "alert",
		HTTPClient:      srv.Client(),
		Engine:          eng,
	})
	if err != nil {
		t.Fatalf("EvaluatePatrolOutcome: %v", err)
	}
	if pat.Severity != "normal_silent" || pat.ShouldNotify {
		t.Fatalf("unexpected patrol verdict: %+v", pat)
	}

	// 5. Notification Urgency
	notif, err := EvaluateNotificationUrgency(context.Background(), st, NotificationGateRequest{
		Kind:       "task_completed",
		Title:      "定时巡检完成",
		Message:    "无变化，一切正常",
		HTTPClient: srv.Client(),
		Engine:     eng,
	})
	if err != nil {
		t.Fatalf("EvaluateNotificationUrgency: %v", err)
	}
	if !notif.ShouldDrop || notif.Urgency != "drop_noise" {
		t.Fatalf("unexpected notification verdict: %+v", notif)
	}

	// 6. Meeting Action Gate
	mtg, err := EvaluateMeetingActionGate(context.Background(), st, MeetingGateRequest{
		Title:           "周会",
		PreviousSummary: "已确认本周发布计划",
		NewTranscript:   "喂喂听得到吗？哈哈好，等一下张三进会",
		HTTPClient:      srv.Client(),
		Engine:          eng,
	})
	if err != nil {
		t.Fatalf("EvaluateMeetingActionGate: %v", err)
	}
	if !mtg.ShouldSkipIncrementalSummary || mtg.HasSubstantiveUpdate || mtg.HasActionItemOrDecision {
		t.Fatalf("unexpected meeting gate verdict: %+v", mtg)
	}
}
