package websentinel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func TestCheckSentinelNoiseGateSuppressesHighConfidenceNoiseAndPassesActionable(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "websentinel_noise.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		summary, _ := body.State["summary"].(string)

		w.Header().Set("Content-Type", "application/json")
		switch summary {
		case "时钟刷新 10:01 -> 10:02":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{"signal_type": map[string]any{"choice": "ui_noise", "confidence": 0.93}},
			})
		case "疑似列表抖动但置信度偏低":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{"signal_type": map[string]any{"choice": "ui_noise", "confidence": 0.65}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{"signal_type": map[string]any{"choice": "actionable", "confidence": 0.95}},
			})
		}
	}))
	t.Cleanup(srv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-noise",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}

	svc := &Service{options: Options{Store: st}}

	// 1. High-confidence UI noise -> suppressed
	if reason, isNoise := svc.checkSentinelNoiseGate(ctx, EventRecord{
		RuleName: "OA 列表监控",
		Summary:  "时钟刷新 10:01 -> 10:02",
	}); !isNoise || reason == "" {
		t.Fatalf("expected high-confidence UI noise suppressed, got isNoise=%v reason=%q", isNoise, reason)
	}

	// 2. Low-confidence UI noise (< 0.82) -> NOT suppressed (fail-open so real items are never dropped)
	if _, isNoise := svc.checkSentinelNoiseGate(ctx, EventRecord{
		RuleName: "OA 列表监控",
		Summary:  "疑似列表抖动但置信度偏低",
	}); isNoise {
		t.Fatalf("expected low-confidence noise to pass through safely")
	}

	// 3. Actionable approval item -> NOT suppressed
	if _, isNoise := svc.checkSentinelNoiseGate(ctx, EventRecord{
		RuleName: "OA 审批监控",
		Summary:  "新增 1 条生产网络变更审批单",
	}); isNoise {
		t.Fatalf("expected actionable approval item to pass through")
	}
}
