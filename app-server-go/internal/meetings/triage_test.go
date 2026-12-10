package meetings

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/store"
)

type allowMeetingsAuth struct{}

func (allowMeetingsAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

func TestMeetingsTriageEndpointAndIncrementalNoopSkip(t *testing.T) {
	var llmCalls atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"title":"周会","summary":"已更新","topics":[],"decisions":[],"risks":[],"action_items":[],"minutes_markdown":"# 周会"}`}},
			},
		})
	}))
	defer llmSrv.Close()

	decSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"has_substantive_update":      map[string]any{"choice": "no", "confidence": 0.94},
				"has_action_item_or_decision": map[string]any{"choice": "no", "confidence": 0.96},
				"reminder_priority":           map[string]any{"choice": "none", "confidence": 0.98},
			},
		})
	}))
	defer decSrv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "meetings_triage.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:        "official",
		CustomURL:   decSrv.URL,
		CustomModel: "google/gemini-decision-1",
	}, false)
	_ = st.SetPreference(ctx, "services:jev_api_key", "k", false)

	// Configure custom summary LLM so Summarize would normally call llmSrv.
	_ = st.SetPreference(ctx, PrefMeetingsSettings, MeetingSettings{
		ModelSource: "custom",
		BaseURL:     llmSrv.URL + "/v1",
		APIKey:      "sk-test",
		Model:       "gpt-test",
	}, false)

	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowMeetingsAuth{},
		HTTPClient: decSrv.Client(),
	}).(*handler)

	// 1. Direct POST /api/v1/meetings/triage
	if !Matches(http.MethodPost, BasePath+"/triage") {
		t.Fatal("expected Matches to accept POST /api/v1/meetings/triage")
	}
	triageBody, _ := json.Marshal(map[string]any{
		"title":            "研发周会",
		"previous_summary": "确定本周发布窗口",
		"new_transcript":   "喂喂，听得见吗？等一下李四上线。",
	})
	req := httptest.NewRequest(http.MethodPost, BasePath+"/triage", bytes.NewReader(triageBody))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("triage status=%d body=%s", w.Code, w.Body.String())
	}

	// 2. Incremental Summarize skips expensive main LLM call when chunk is small talk!
	resp, err := h.Summarize(ctx, SummarizeRequest{
		Title:           "研发周会",
		Incremental:     true,
		PreviousSummary: "确定本周发布窗口",
		NewTranscript:   "喂喂，听得见吗？等一下李四上线。",
	})
	if err != nil {
		t.Fatalf("Summarize incremental noop: %v", err)
	}
	if !resp.SkippedNoop || resp.Summary != "确定本周发布窗口" || resp.Triage == nil {
		t.Fatalf("expected SkippedNoop=true preserving previous summary, got %+v", resp)
	}
	if llmCalls.Load() != 0 {
		t.Fatalf("expected 0 main LLM calls on noop incremental chunk, got %d", llmCalls.Load())
	}

	// 3. Force=true bypasses noop gate and calls main LLM.
	resp2, err := h.Summarize(ctx, SummarizeRequest{
		Title:           "研发周会",
		Incremental:     true,
		Force:           true,
		PreviousSummary: "确定本周发布窗口",
		NewTranscript:   "喂喂，听得见吗？等一下李四上线。",
	})
	if err != nil {
		t.Fatalf("Summarize force: %v", err)
	}
	if resp2.SkippedNoop || llmCalls.Load() != 1 {
		t.Fatalf("expected Force=true to invoke main LLM once, skipped=%v calls=%d", resp2.SkippedNoop, llmCalls.Load())
	}
}
