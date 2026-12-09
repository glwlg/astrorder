package decision

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func openDecisionTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "decision_test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestEngineEvaluateCachesAndTracksTelemetry(t *testing.T) {
	st := openDecisionTestStore(t)
	ctx := context.Background()

	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"bucket": map[string]any{"choice": "strategic", "confidence": 0.91},
			},
		})
	}))
	t.Cleanup(srv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-test",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}

	eng := NewEngine(16)
	req := EvalRequest{
		Feature:            "test.classify",
		State:              map[string]any{"text": "core architecture"},
		Questions:          map[string]any{"bucket": map[string]any{"type": "choice", "criteria": map[string]string{"strategic": "core", "routine": "other"}}},
		CacheKey:           "k1",
		CacheTTL:           time.Minute,
		RequireSafeChannel: true,
	}

	res1, err := eng.Evaluate(ctx, st, req)
	if err != nil {
		t.Fatalf("Evaluate 1: %v", err)
	}
	if res1.Cached || res1.Choice("bucket").Choice != "strategic" || res1.Choice("bucket").Confidence != 0.91 {
		t.Fatalf("unexpected res1: %+v", res1)
	}
	res2, err := eng.Evaluate(ctx, st, req)
	if err != nil {
		t.Fatalf("Evaluate 2: %v", err)
	}
	if !res2.Cached || calls != 1 {
		t.Fatalf("expected cache hit on second call, cached=%v calls=%d", res2.Cached, calls)
	}

	stats := eng.Stats()
	if stats.TotalCalls != 2 || stats.TotalCacheHits != 1 || stats.TotalSuccesses != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestEngineHonorsExplicitSensitiveSafeOnGateway(t *testing.T) {
	st := openDecisionTestStore(t)
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{"ok": map[string]any{"choice": "yes", "confidence": 0.9}},
		})
	}))
	t.Cleanup(srv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-test",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}

	// Explicitly mark this private gateway as SensitiveSafe=false -> must block when RequireSafeChannel=true
	f := false
	k := "sk-test"
	tr := true
	_, _, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		ID:            "prv_gw_unchecked",
		Name:          "Magpie LAN",
		Protocol:      llmcompat.ProtocolOpenAI,
		Vendor:        aiprovider.VendorMagpie,
		BaseURL:       srv.URL + "/v1",
		APIKey:        &k,
		Enabled:       &tr,
		SensitiveSafe: &f,
	})
	if err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}

	eng := NewEngine(8)
	res, err := eng.Evaluate(ctx, st, EvalRequest{
		Feature:            "test.guard",
		State:              map[string]any{"secret": "x"},
		Questions:          map[string]any{"ok": map[string]any{"type": "choice", "criteria": map[string]string{"yes": "y", "no": "n"}}},
		RequireSafeChannel: true,
	})
	if !errors.Is(err, ErrBlockedExternal) || !res.BlockedExternal {
		t.Fatalf("expected ErrBlockedExternal when gateway explicitly unchecked, got err=%v res=%+v", err, res)
	}
}
