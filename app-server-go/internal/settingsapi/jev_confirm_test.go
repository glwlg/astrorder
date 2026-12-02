package settingsapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestJevQuickConfirmUnconfiguredReturnsFallbackSignal(t *testing.T) {
	t.Setenv("JEV_API_KEY", "")
	t.Setenv("TYPESAFE_API_KEY", "")
	h := newHandler(t, nil).(*handler)
	w := call(h, http.MethodPost, "/api/v1/services/jev/quick-confirm", `{"text":"确认现在提交并推送吗？"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp quickConfirmResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Configured || resp.Source != "unconfigured" || resp.NeedsConfirm {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestJevQuickConfirmUsesDecisionModelWithLast200RunesAndCaches(t *testing.T) {
	h := newHandler(t, nil).(*handler)
	calls := 0
	var seenState string
	h.HTTPClient = &http.Client{
		Transport: jevTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			seenState, _ = body["state"].(string)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{
					"answers": {
						"needs_confirmation": {"choice": "yes", "confidence": 0.96},
						"action_kind": {"choice": "commit_push", "confidence": 0.94}
					}
				}`)),
			}, nil
		}),
	}

	if w := call(h, http.MethodPost, "/api/v1/services/jev/config", `{"api_key":"fixture-key"}`); w.Code != http.StatusOK {
		t.Fatalf("config failed: %d %s", w.Code, w.Body.String())
	}

	longPrefix := strings.Repeat("历史详情", 80) // 320 runes > 200
	tail := "确认现在提交并推送吗？"
	payload, _ := json.Marshal(map[string]string{"text": longPrefix + "\n" + tail})

	w1 := call(h, http.MethodPost, "/api/v1/services/jev/quick-confirm", string(payload))
	if w1.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w1.Code, w1.Body.String())
	}
	var resp1 quickConfirmResponse
	if err := json.Unmarshal(w1.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	if !resp1.Configured || resp1.Source != "decision_model" || !resp1.NeedsConfirm || resp1.Kind != "commit_push" {
		t.Fatalf("unexpected resp1: %+v", resp1)
	}
	if len([]rune(seenState)) > quickConfirmMaxRunes {
		t.Fatalf("expected state trimmed to <= %d runes, got %d", quickConfirmMaxRunes, len([]rune(seenState)))
	}
	if !strings.HasSuffix(seenState, tail) {
		t.Fatalf("expected state to end with tail %q, got %q", tail, seenState)
	}

	// Second identical call hits in-memory cache without re-invoking upstream
	w2 := call(h, http.MethodPost, "/api/v1/services/jev/quick-confirm", string(payload))
	if w2.Code != http.StatusOK {
		t.Fatalf("cached call failed: %d", w2.Code)
	}
	if calls != 1 {
		t.Fatalf("expected 1 upstream call due to cache, got %d", calls)
	}
}

func TestJevQuickConfirmFallsBackGracefullyOnUpstreamFailure(t *testing.T) {
	h := newHandler(t, nil).(*handler)
	h.HTTPClient = &http.Client{
		Transport: jevTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("upstream down")),
			}, nil
		}),
	}
	if w := call(h, http.MethodPost, "/api/v1/services/jev/config", `{"api_key":"fixture-key"}`); w.Code != http.StatusOK {
		t.Fatalf("config failed: %d", w.Code)
	}
	w := call(h, http.MethodPost, "/api/v1/services/jev/quick-confirm", `{"text":"确认继续吗？"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected graceful 200 fallback, got %d %s", w.Code, w.Body.String())
	}
	var resp quickConfirmResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Configured || resp.Source != "fallback" || resp.NeedsConfirm {
		t.Fatalf("unexpected fallback resp: %+v", resp)
	}
}

func TestTrimQuickConfirmTailStripsPluginAppendicesAndRules(t *testing.T) {
	confirmLine := "请回复 **确认** 后，我将把这批改动提交并推送到 `origin/master`。"
	longGuidance := "- `forms`: Kept `autocorrect=\"off\" autocapitalize=\"none\" spellcheck=\"false\"` strictly on the technical `node_id` field while leaving text defaults open (no Latin-only restriction) on the Chinese `display_name` inputs, wrapped the list filter in `<search>`, linked labels/help/errors via `for` / `aria-describedby` / `aria-invalid`, and validated on `blur` / `submit` while clearing errors on `input`."

	cases := []struct {
		name string
		raw  string
	}{
		{"hr_and_bold_single_nl", confirmLine + "\n\n---\n**Modern Web Guidance**\n" + longGuidance},
		{"hr_and_h3_bold", confirmLine + "\n\n---\n\n### **Modern Web Guidance**\n\n" + longGuidance},
		{"crlf", confirmLine + "\r\n\r\n---\r\n\r\n### Modern Web Guidance\r\n\r\n" + longGuidance},
		{"details_block", confirmLine + "\n\n<details><summary>Plugin Output</summary>\n" + longGuidance + "\n</details>"},
		{"plugin_footnote", confirmLine + "\n\n*(Modern Web Guidance: Checked forms guide.)*"},
		{"cn_plugin_heading", confirmLine + "\n\n### 插件执行摘要\n- rtk: saved 420 tokens"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := trimQuickConfirmTail(tc.raw, quickConfirmMaxRunes)
			if !strings.Contains(got, confirmLine) {
				t.Fatalf("expected confirm line preserved, got %q", got)
			}
			if strings.Contains(got, "Modern Web Guidance") || strings.Contains(got, "aria-describedby") || strings.Contains(got, "rtk:") || strings.HasSuffix(got, "---") {
				t.Fatalf("expected plugin appendix and hr stripped, got %q", got)
			}
		})
	}
}
