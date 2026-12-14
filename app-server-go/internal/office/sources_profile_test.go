package office

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/officepersona"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

func TestOfficeProfileGetAndPut(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "profile.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowAllAuth{},
	})

	// Initial GET returns defaults
	req := httptest.NewRequest(http.MethodGet, BasePath+"/profile", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET profile status=%d body=%s", rec.Code, rec.Body.String())
	}

	// PUT custom persona
	payload := officepersona.OfficePersona{
		DisplayName:     "陈思",
		Role:            "运营总监",
		Department:      "战略运营部",
		DefaultAudience: "集团执委会",
		WritingStyle:    "formal_doc",
		ToneRules:       "数据必须附带同比环比",
		Glossary:        "星序、GMV",
		AvoidWords:      "内部测试机",
		AutoInjectChat:  true,
	}
	raw, _ := json.Marshal(payload)
	putReq := httptest.NewRequest(http.MethodPut, BasePath+"/profile", bytes.NewReader(raw))
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT profile status=%d body=%s", putRec.Code, putRec.Body.String())
	}

	// Reload via officepersona.Load and verify prompt section
	loaded := officepersona.Load(t.Context(), st)
	if loaded.DisplayName != "陈思" || loaded.WritingStyle != "formal_doc" || !loaded.AutoInjectChat {
		t.Fatalf("unexpected loaded persona: %+v", loaded)
	}
	prompt := officepersona.PromptSection(loaded)
	if !strings.Contains(prompt, "运营总监") || !strings.Contains(prompt, "同比环比") {
		t.Fatalf("expected persona prompt details, got: %s", prompt)
	}

	// Second PUT updates existing preference row and persists auto_inject_chat=false
	payload.Role = "运维团队小组长"
	payload.WritingStyle = "concise_exec"
	payload.AutoInjectChat = false
	raw2, _ := json.Marshal(payload)
	putReq2 := httptest.NewRequest(http.MethodPut, BasePath+"/profile", bytes.NewReader(raw2))
	putRec2 := httptest.NewRecorder()
	h.ServeHTTP(putRec2, putReq2)
	if putRec2.Code != http.StatusOK {
		t.Fatalf("second PUT profile status=%d body=%s", putRec2.Code, putRec2.Body.String())
	}

	getReq2 := httptest.NewRequest(http.MethodGet, BasePath+"/profile", nil)
	getRec2 := httptest.NewRecorder()
	h.ServeHTTP(getRec2, getReq2)
	if getRec2.Code != http.StatusOK {
		t.Fatalf("second GET profile status=%d body=%s", getRec2.Code, getRec2.Body.String())
	}
	var refreshed officepersona.OfficePersona
	if err := json.Unmarshal(getRec2.Body.Bytes(), &refreshed); err != nil {
		t.Fatalf("decode refreshed profile: %v", err)
	}
	if refreshed.AutoInjectChat {
		t.Fatalf("expected auto_inject_chat=false to persist across refresh, got: %+v", refreshed)
	}
	if refreshed.Role != "运维团队小组长" || refreshed.WritingStyle != "concise_exec" {
		t.Fatalf("expected updated persona fields to persist, got: %+v", refreshed)
	}
}

func TestRecentDocsAndSourcesExtractSynthesize(t *testing.T) {
	ws := t.TempDir()
	mdPath := filepath.Join(ws, "Q4方案.md")
	csvPath := filepath.Join(ws, "预算表.csv")
	if err := os.WriteFile(mdPath, []byte("# Q4 推进方案\n\n目标是提升客户续费率 15%。"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(csvPath, []byte("部门,预算\n运营部,120000\n市场部,85000\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		AllowedRoots: []string{ws},
	})
	h := NewHandler(Options{
		Authorizer: allowAllAuth{},
		Resolver:   resolver,
	})

	// 1. Recent docs scan
	recDocsReq := httptest.NewRequest(http.MethodGet, BasePath+"/recent-docs?workspace="+ws, nil)
	recDocsRes := httptest.NewRecorder()
	h.ServeHTTP(recDocsRes, recDocsReq)
	if recDocsRes.Code != http.StatusOK {
		t.Fatalf("recent-docs status=%d body=%s", recDocsRes.Code, recDocsRes.Body.String())
	}
	var docsPayload struct {
		Items []RecentOfficeDoc `json:"items"`
	}
	if err := json.Unmarshal(recDocsRes.Body.Bytes(), &docsPayload); err != nil {
		t.Fatal(err)
	}
	if len(docsPayload.Items) != 2 {
		t.Fatalf("expected 2 recent docs, got %d: %+v", len(docsPayload.Items), docsPayload.Items)
	}

	// 2. Multi-doc extract
	extractBody, _ := json.Marshal(SourcesExtractRequest{
		Paths: []string{mdPath, csvPath},
	})
	extReq := httptest.NewRequest(http.MethodPost, BasePath+"/sources/extract", bytes.NewReader(extractBody))
	extRes := httptest.NewRecorder()
	h.ServeHTTP(extRes, extReq)
	if extRes.Code != http.StatusOK {
		t.Fatalf("sources/extract status=%d body=%s", extRes.Code, extRes.Body.String())
	}
	var extPayload SourcesExtractResponse
	if err := json.Unmarshal(extRes.Body.Bytes(), &extPayload); err != nil {
		t.Fatal(err)
	}
	if len(extPayload.Sources) != 2 || !strings.Contains(extPayload.AssembledContext, "[资料 1]") || !strings.Contains(extPayload.AssembledContext, "120000") {
		t.Fatalf("unexpected extract output: %+v", extPayload)
	}

	// 3. Synthesize in prompt_only mode
	synthBody, _ := json.Marshal(SourcesSynthesizeRequest{
		Paths:       []string{mdPath, csvPath},
		Action:      "compare",
		Instruction: "对比方案目标与预算匹配度",
		Mode:        "prompt_only",
	})
	synthReq := httptest.NewRequest(http.MethodPost, BasePath+"/sources/synthesize", bytes.NewReader(synthBody))
	synthRes := httptest.NewRecorder()
	h.ServeHTTP(synthRes, synthReq)
	if synthRes.Code != http.StatusOK {
		t.Fatalf("sources/synthesize status=%d body=%s", synthRes.Code, synthRes.Body.String())
	}
	var synthPayload SourcesSynthesizeResponse
	if err := json.Unmarshal(synthRes.Body.Bytes(), &synthPayload); err != nil {
		t.Fatal(err)
	}
	if synthPayload.Mode != "prompt_only" || !strings.Contains(synthPayload.AssembledPrompt, "对比方案目标与预算匹配度") {
		t.Fatalf("unexpected synthesize payload: %+v", synthPayload)
	}
}

func TestRecentDocsAndExtractVideoAudioSubtitleAssets(t *testing.T) {
	ws := t.TempDir()
	srtPath := filepath.Join(ws, "subtitles_zh.srt")
	mp4Path := filepath.Join(ws, "astrorder-keynote.mp4")
	wavPath := filepath.Join(ws, "voice_01.wav")
	if err := os.WriteFile(srtPath, []byte("1\n00:00:00,450 --> 00:00:04,010\n星序 · 群星各有所长，协作自有秩序。\n\n2\n00:00:04,150 --> 00:00:08,000\n原生直连多款智能体。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mp4Path, []byte("fake-mp4-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wavPath, []byte("RIFFfakewav"), 0o644); err != nil {
		t.Fatal(err)
	}

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		AllowedRoots: []string{ws},
	})
	h := NewHandler(Options{
		Authorizer: allowAllAuth{},
		Resolver:   resolver,
	})

	recDocsReq := httptest.NewRequest(http.MethodGet, BasePath+"/recent-docs?workspace="+ws, nil)
	recDocsRes := httptest.NewRecorder()
	h.ServeHTTP(recDocsRes, recDocsReq)
	if recDocsRes.Code != http.StatusOK {
		t.Fatalf("recent-docs status=%d body=%s", recDocsRes.Code, recDocsRes.Body.String())
	}
	var docsPayload struct {
		Items []RecentOfficeDoc `json:"items"`
	}
	if err := json.Unmarshal(recDocsRes.Body.Bytes(), &docsPayload); err != nil {
		t.Fatal(err)
	}
	if len(docsPayload.Items) != 3 {
		t.Fatalf("expected 3 media/subtitle recent docs, got %d: %+v", len(docsPayload.Items), docsPayload.Items)
	}

	extractBody, _ := json.Marshal(SourcesExtractRequest{
		Paths: []string{srtPath, mp4Path, wavPath},
	})
	extReq := httptest.NewRequest(http.MethodPost, BasePath+"/sources/extract", bytes.NewReader(extractBody))
	extRes := httptest.NewRecorder()
	h.ServeHTTP(extRes, extReq)
	if extRes.Code != http.StatusOK {
		t.Fatalf("sources/extract status=%d body=%s", extRes.Code, extRes.Body.String())
	}
	var extPayload SourcesExtractResponse
	if err := json.Unmarshal(extRes.Body.Bytes(), &extPayload); err != nil {
		t.Fatal(err)
	}
	if len(extPayload.Sources) != 3 {
		t.Fatalf("expected 3 extracted sources, got %+v", extPayload.Sources)
	}
	if extPayload.Sources[0].Kind != "subtitle" || !strings.Contains(extPayload.Sources[0].Excerpt, "[00:00:00.450] 星序") {
		t.Fatalf("unexpected subtitle extract: %+v", extPayload.Sources[0])
	}
	if extPayload.Sources[1].Kind != "video" || !strings.Contains(extPayload.Sources[1].Excerpt, "视频审片台") {
		t.Fatalf("unexpected video extract: %+v", extPayload.Sources[1])
	}
	if extPayload.Sources[2].Kind != "audio" || !strings.Contains(extPayload.Sources[2].Excerpt, "音频试听器") {
		t.Fatalf("unexpected audio extract: %+v", extPayload.Sources[2])
	}
}
