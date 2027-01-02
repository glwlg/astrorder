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

func TestSelfTravelGeneratesFilmPostcardServesPrivatelyAndManagesBookmarkAndDelete(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/test.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	h.repo.now = func() time.Time { return time.Date(2026, 12, 24, 15, 30, 0, 0, time.Local) }

	// Minimal valid JPEG header (>16 bytes)
	sampleJPG := []byte{
		0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01,
		0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xff, 0xd9,
	}

	var receivedFilmPrompt string
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, ":generateContent") {
			var req struct {
				Contents []struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"contents"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.Contents) > 0 && len(req.Contents[0].Parts) > 0 {
				receivedFilmPrompt = req.Contents[0].Parts[0].Text
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{{
					"content": map[string]any{
						"parts": []map[string]any{{
							"inlineData": map[string]any{
								"mimeType": "image/jpeg",
								"data":     base64.StdEncoding.EncodeToString(sampleJPG),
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

	// Use custom RoundTripper that intercepts public weather/RSS lookups without external network in unit test.
	h.repo.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasPrefix(req.URL.String(), imgSrv.URL) {
				return http.DefaultTransport.RoundTrip(req)
			}
			rec := httptest.NewRecorder()
			switch {
			case strings.Contains(req.URL.Host, "geocoding-api.open-meteo.com"):
				rec.Header().Set("Content-Type", "application/json")
				_, _ = rec.WriteString(`{"results":[{"name":"哈尔滨","country":"中国","latitude":45.8038,"longitude":126.5349,"timezone":"Asia/Shanghai"}]}`)
			case strings.Contains(req.URL.Host, "api.open-meteo.com"):
				rec.Header().Set("Content-Type", "application/json")
				_, _ = rec.WriteString(`{"timezone":"Asia/Shanghai","current":{"time":"2026-12-24T17:15","temperature_2m":-12.4,"weather_code":73,"is_day":0}}`)
			case strings.Contains(req.URL.Host, "news.google.com"):
				rec.Header().Set("Content-Type", "application/xml")
				_, _ = rec.WriteString(`<rss><channel><item><title>哈尔滨冰雪大世界今晚亮灯迎客 - 本地快讯</title></item></channel></rss>`)
			default:
				rec.WriteHeader(http.StatusNotFound)
			}
			return rec.Result(), nil
		}),
	}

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
		t.Fatal(err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "ssh-agy-1", "kind": "antigravity-ssh", "name": "Antigravity · WSL",
		"status": "ready", "capabilities": map[string]any{}, "control_state": "owned",
		"updated_at": h.repo.now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	var gotBrainPrompt string
	h.SetSelfNativeAgent(func(_ context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
		gotBrainPrompt = req.Prompt
		reply := `{
			"spot": "哈尔滨 · 中央大街与松花江畔",
			"happening": "冰雪大世界今晚亮灯",
			"title": "零下十二度的面包石雪夜",
			"note": "傍晚溜来哈尔滨凑冰雪大世界亮灯的热闹，雪粒打在中央大街的面包石上沙沙响，路边烤红肠的热气混着冻梨的甜味，让人瞬间把白天的杂念全放空了。",
			"souvenir": "中央大街转角老俄式书店二楼靠窗座位，适合下雪夜喝热红酒",
			"image_prompt": "Candid 35mm night street photograph on cobblestone avenue in Harbin during light snowfall, glowing amber street lamps, warm steam from street vendor, CineStill 800T film grain"
		}`
		return SelfNativeTurnResult{SessionID: "trv-sess-1", Content: reply}, nil
	}, nil)

	rev0 := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev0, Realms: []string{}}); err != nil {
		t.Fatal(err)
	}
	s, _ := h.repo.loadSelf(ctx)
	s.Realms = []string{"realm_work"}
	s.attention.AgentID = "ssh-agy-1"
	s.attention.Enabled = true
	s.attention.TravelState.WantDest = "哈尔滨"
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}

	if err := h.runSelfTravel(ctx, &s, h.repo.now(), "manual"); err != nil {
		t.Fatalf("runSelfTravel: %v", err)
	}

	// Verify live weather + live news happening reached the brain prompt!
	if !strings.Contains(gotBrainPrompt, "降雪") || !strings.Contains(gotBrainPrompt, "冰雪大世界今晚亮灯") {
		t.Fatalf("expected live weather and happening grounded in prompt, got: %s", gotBrainPrompt)
	}
	if !strings.Contains(receivedFilmPrompt, "35mm") {
		t.Fatalf("expected 35mm documentary film prompt sent to image model, got: %q", receivedFilmPrompt)
	}

	reloaded, _ := h.repo.loadSelf(ctx)
	if len(reloaded.attention.TravelState.Postcards) != 1 {
		t.Fatalf("expected 1 postcard, got %d", len(reloaded.attention.TravelState.Postcards))
	}
	card := reloaded.attention.TravelState.Postcards[0]
	if card.Weather != "降雪 -12°C · 夜间" || card.LocalTime != "17:15" || card.ImageStatus != "ready" {
		t.Fatalf("unexpected postcard: %+v", card)
	}

	// Serve private postcard image
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, card.ImageURL, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("expected 200 image/jpeg, got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// Mindstream includes latest_postcard
	flow := reloaded.mindstream("", h.repo.now().Unix())
	if flow["latest_postcard"] == nil {
		t.Fatalf("expected latest_postcard in mindstream")
	}

	// Verify flow=1 HTTP PATCH supports travel_bookmark and travel_dismiss cleanly (no 400)
	flowBmBody := `{"action":"travel_bookmark","postcard_id":"` + card.ID + `","revision":` + strconv.Itoa(reloaded.Revision) + `}`
	recFlowBm := httptest.NewRecorder()
	h.ServeHTTP(recFlowBm, httptest.NewRequest(http.MethodPatch, BasePath+"/self?flow=1", strings.NewReader(flowBmBody)))
	if recFlowBm.Code != http.StatusOK {
		t.Fatalf("expected 200 on flow=1 travel_bookmark, got %d: %s", recFlowBm.Code, recFlowBm.Body.String())
	}
	afterBm, _ := h.repo.loadSelf(ctx)
	if !afterBm.attention.TravelState.Postcards[0].Bookmarked {
		t.Fatalf("expected postcard bookmarked via flow=1")
	}

	flowDisBody := `{"action":"travel_dismiss","postcard_id":"` + card.ID + `","revision":` + strconv.Itoa(afterBm.Revision) + `}`
	recFlowDis := httptest.NewRecorder()
	h.ServeHTTP(recFlowDis, httptest.NewRequest(http.MethodPatch, BasePath+"/self?flow=1", strings.NewReader(flowDisBody)))
	if recFlowDis.Code != http.StatusOK {
		t.Fatalf("expected 200 on flow=1 travel_dismiss, got %d: %s", recFlowDis.Code, recFlowDis.Body.String())
	}
	afterDis, _ := h.repo.loadSelf(ctx)
	if afterDis.mindstream("", h.repo.now().Unix())["latest_postcard"] != nil {
		t.Fatalf("expected dismissed postcard hidden from mindstream banner")
	}
	if len(afterDis.attention.TravelState.Postcards) != 1 {
		t.Fatalf("expected dismissed postcard still kept in album")
	}

	rev2 := afterDis.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "travel_keep", PostcardID: card.ID, Revision: &rev2}); err != nil {
		t.Fatalf("keep: %v", err)
	}
	afterKeep, _ := h.repo.loadSelf(ctx)
	if len(afterKeep.attention.Topics) == 0 {
		t.Fatalf("expected travel_keep to create topic")
	}

	rev3 := afterKeep.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "travel_delete", PostcardID: card.ID, Revision: &rev3}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	recGone := httptest.NewRecorder()
	h.ServeHTTP(recGone, httptest.NewRequest(http.MethodGet, card.ImageURL, nil))
	if recGone.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", recGone.Code)
	}
}
