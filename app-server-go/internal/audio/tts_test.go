package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/store"
)

func TestSanitizeTTSText(t *testing.T) {
	raw := "### **收到**，已把 [OpsCore 巡检](https://example.com) 派给后台处理。```go\nfmt.Println()\n```"
	got := SanitizeTTSText(raw)
	if strings.Contains(got, "###") || strings.Contains(got, "**") || strings.Contains(got, "fmt.Println") || strings.Contains(got, "https://") {
		t.Fatalf("unexpected markdown residue: %q", got)
	}
	if !strings.Contains(got, "OpsCore 巡检") {
		t.Fatalf("expected link label preserved, got %q", got)
	}

	long := strings.Repeat("甲", 320)
	trimmed := SanitizeTTSText(long)
	if len([]rune(trimmed)) > ttsMaxRunes+1 {
		t.Fatalf("expected trimmed <= %d runes, got %d", ttsMaxRunes+1, len([]rune(trimmed)))
	}
}

func TestHandleTTS(t *testing.T) {
	svc, err := NewService(Options{
		Authorizer:  testAuthenticator(),
		ResourceDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	var gotText, gotVoice string
	var gotRate float64
	svc.ttsSynthesize = func(_ context.Context, text string, voice string, rate float64) ([]byte, error) {
		gotText = text
		gotVoice = voice
		gotRate = rate
		return []byte("RIFFxxxxWAVE"), nil
	}

	if !Matches(http.MethodPost, "/api/v1/audio/tts") {
		t.Fatal("expected POST /api/v1/audio/tts to match")
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/audio/tts", strings.NewReader(`{"text":"**好的**，已派发。","voice":"female","rate":1.2}`))
	req.Header.Set("Authorization", "Bearer test-secret")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/wav" {
		t.Fatalf("expected audio/wav, got %q", ct)
	}
	if !bytes.Equal(rec.Body.Bytes(), []byte("RIFFxxxxWAVE")) {
		t.Fatalf("unexpected wav body: %q", rec.Body.String())
	}
	if gotText != "好的 ，已派发。" && gotText != "好的，已派发。" {
		t.Fatalf("unexpected sanitized text: %q", gotText)
	}
	if gotVoice != "female" || gotRate != 1.2 {
		t.Fatalf("unexpected voice/rate: %q %v", gotVoice, gotRate)
	}

	// Empty text -> 400
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/audio/tts", strings.NewReader(`{"text":"   "}`))
	badReq.Header.Set("Authorization", "Bearer test-secret")
	badRec := httptest.NewRecorder()
	svc.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty text, got %d", badRec.Code)
	}
}

func TestBLERemoteGlobalRouteHook(t *testing.T) {
	pub := newRecordingPublisher()
	mgr := newBLERemoteVoiceManager(Options{Publisher: pub}, nil, context.Background())

	var hookedState string
	var hookedText string
	mgr.SetRemoteVoiceHook(func(state string, payload map[string]any) bool {
		hookedState = state
		if s, ok := payload["text"].(string); ok {
			hookedText = s
		}
		return true
	})

	// Default route_mode is "concierge" -> hook runs and handled_by_concierge is true
	mgr.publishEvent("done", map[string]any{"text": "帮我看看可信空间进展"})
	if hookedState != "done" || hookedText != "帮我看看可信空间进展" {
		t.Fatalf("expected hook called, got state=%q text=%q", hookedState, hookedText)
	}
	ev := <-pub.notify
	if ev.data["handled_by_concierge"] != true || ev.data["route_mode"] != bleRemoteRouteModeConcierge {
		t.Fatalf("expected handled_by_concierge=true route_mode=concierge, got %#v", ev.data)
	}

	// Switching to focused_input skips concierge hook
	hookedState = ""
	if err := mgr.SetRouteMode(bleRemoteRouteModeFocusedInput); err != nil {
		t.Fatalf("SetRouteMode: %v", err)
	}
	mgr.publishEvent("done", map[string]any{"text": "写进聊天框"})
	if hookedState != "" {
		t.Fatalf("expected hook skipped in focused_input mode, got %q", hookedState)
	}
	ev2 := <-pub.notify
	if ev2.data["handled_by_concierge"] != false || ev2.data["route_mode"] != bleRemoteRouteModeFocusedInput {
		t.Fatalf("expected handled_by_concierge=false route_mode=focused_input, got %#v", ev2.data)
	}
}

type fakeLocalTTSEngine struct {
	lastText  string
	lastSID   int
	lastSpeed float64
	sr        int
	speakers  int
}

func (f *fakeLocalTTSEngine) Synthesize(text string, sid int, speed float64) ([]float32, int, error) {
	f.lastText = text
	f.lastSID = sid
	f.lastSpeed = speed
	return []float32{0.0, 0.25, -0.25, 0.5, -0.5, 0.0}, f.sr, nil
}
func (f *fakeLocalTTSEngine) SampleRate() int  { return f.sr }
func (f *fakeLocalTTSEngine) NumSpeakers() int { return f.speakers }
func (f *fakeLocalTTSEngine) Close()           {}

func TestResolveCloudTTSEndpoint(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"http://127.0.0.1:4000/v1/audio/speech", "http://127.0.0.1:4000/v1/audio/speech"},
		{"http://127.0.0.1:4000/v1/audio/speech/", "http://127.0.0.1:4000/v1/audio/speech"},
		{"https://api.openai.com/v1", "https://api.openai.com/v1/audio/speech"},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1/", "https://dashscope.aliyuncs.com/compatible-mode/v1/audio/speech"},
		{"http://127.0.0.1:4000", "http://127.0.0.1:4000/v1/audio/speech"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := resolveCloudTTSEndpoint(tc.in); got != tc.want {
			t.Errorf("resolveCloudTTSEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTTSConfigAndCloudRouting(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	var gotAuth string
	var gotBody map[string]any
	mp3Fake := []byte{'I', 'D', '3', 0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" {
			http.Error(w, "wrong path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3Fake)
	}))
	defer upstream.Close()

	svc, err := NewService(Options{
		Store:       st,
		Authorizer:  testAuthenticator(),
		ResourceDir: t.TempDir(),
		TTSDir:      t.TempDir(),
		HTTPClient:  upstream.Client(),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	if !Matches(http.MethodGet, "/api/v1/audio/tts-config") || !Matches(http.MethodPut, "/api/v1/audio/tts-config") {
		t.Fatal("expected /api/v1/audio/tts-config to match GET and PUT")
	}
	if !Matches(http.MethodGet, "/api/v1/audio/tts-plugin") || !Matches(http.MethodPut, "/api/v1/audio/tts-plugin") {
		t.Fatal("expected /api/v1/audio/tts-plugin to match GET and PUT")
	}

	// Configure cloud TTS via PUT /api/v1/audio/tts-config
	putPayload := map[string]any{
		"engine":         "cloud",
		"cloud_base_url": upstream.URL + "/v1/audio/speech",
		"cloud_api_key":  "sk-secret-token-9999",
		"cloud_model":    "qwen-tts",
		"cloud_voice":    "Serena",
		"cloud_language": "Chinese",
		"default_rate":   1.0,
	}
	rawPut, _ := json.Marshal(putPayload)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/audio/tts-config", bytes.NewReader(rawPut))
	putReq.Header.Set("Authorization", "Bearer test-secret")
	putRec := httptest.NewRecorder()
	svc.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT tts-config failed: %d %s", putRec.Code, putRec.Body.String())
	}

	var pub PublicTTSConfig
	if err := json.Unmarshal(putRec.Body.Bytes(), &pub); err != nil {
		t.Fatalf("decode PublicTTSConfig: %v", err)
	}
	if !pub.CloudConfigured || !pub.CloudAPIKeySet || pub.EffectiveEngine != "cloud" {
		t.Fatalf("unexpected public config: %+v", pub)
	}
	if strings.Contains(putRec.Body.String(), "sk-secret-token-9999") {
		t.Fatal("raw API key leaked in PublicTTSConfig response")
	}

	// Partial update without cloud_api_key must preserve stored secret
	patchReq := httptest.NewRequest(http.MethodPut, "/api/v1/audio/tts-config", strings.NewReader(`{"cloud_voice":"Serena"}`))
	patchReq.Header.Set("Authorization", "Bearer test-secret")
	patchRec := httptest.NewRecorder()
	svc.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("partial PUT failed: %d", patchRec.Code)
	}

	// Synthesize via POST /api/v1/audio/tts
	ttsReq := httptest.NewRequest(http.MethodPost, "/api/v1/audio/tts", strings.NewReader(`{"text":"你好，这是语音合成测试。","voice":"male","rate":1.0}`))
	ttsReq.Header.Set("Authorization", "Bearer test-secret")
	ttsRec := httptest.NewRecorder()
	svc.ServeHTTP(ttsRec, ttsReq)
	if ttsRec.Code != http.StatusOK {
		t.Fatalf("POST tts failed: %d %s", ttsRec.Code, ttsRec.Body.String())
	}
	if ct := ttsRec.Header().Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("expected audio/mpeg, got %q", ct)
	}
	if eng := ttsRec.Header().Get("X-Astrorder-TTS-Engine"); eng != "cloud" {
		t.Fatalf("expected X-Astrorder-TTS-Engine=cloud, got %q", eng)
	}
	if !bytes.Equal(ttsRec.Body.Bytes(), mp3Fake) {
		t.Fatalf("unexpected mp3 body")
	}
	if gotAuth != "Bearer sk-secret-token-9999" {
		t.Fatalf("expected preserved bearer auth, got %q", gotAuth)
	}
	if gotBody["model"] != "qwen-tts" || gotBody["voice"] != "Serena" || gotBody["language"] != "Chinese" {
		t.Fatalf("unexpected upstream payload: %#v", gotBody)
	}
}

func TestTTSLocalPluginAndFallbackChain(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tts-local.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ttsDir := t.TempDir()
	modelDir := filepath.Join(ttsDir, "models", LocalTTSModelDirName)
	runtimeDir := filepath.Join(ttsDir, "runtime")
	_ = os.MkdirAll(modelDir, 0o755)
	_ = os.MkdirAll(runtimeDir, 0o755)
	for _, f := range []string{"model.int8.onnx", "voices.bin", "tokens.txt"} {
		_ = os.WriteFile(filepath.Join(modelDir, f), []byte("stub"), 0o644)
	}
	_ = os.WriteFile(filepath.Join(runtimeDir, sherpaPrimaryTTSWinDL), []byte("stub"), 0o644)

	fakeEng := &fakeLocalTTSEngine{sr: 24000, speakers: 103}
	svc, err := NewService(Options{
		Store:       st,
		Authorizer:  testAuthenticator(),
		ResourceDir: t.TempDir(),
		TTSDir:      ttsDir,
		TTSLoader: func(_, _ string) (LocalTTSEngine, error) {
			return fakeEng, nil
		},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	if err := svc.localTTS.Enable(true, true); err != nil {
		t.Fatalf("localTTS.Enable: %v", err)
	}
	if !svc.localTTS.IsReady() {
		t.Fatal("expected localTTS to be ready")
	}

	// Auto mode with no cloud configured -> routes to local Kokoro engine
	req := httptest.NewRequest(http.MethodPost, "/api/v1/audio/tts", strings.NewReader(`{"text":"本地神经语音测试","voice":"kokoro:10","rate":1.15}`))
	req.Header.Set("Authorization", "Bearer test-secret")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST local tts failed: %d %s", rec.Code, rec.Body.String())
	}
	if eng := rec.Header().Get("X-Astrorder-TTS-Engine"); eng != "local" {
		t.Fatalf("expected X-Astrorder-TTS-Engine=local, got %q", eng)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/wav" {
		t.Fatalf("expected audio/wav, got %q", ct)
	}
	if fakeEng.lastSID != 10 {
		t.Fatalf("expected sid=10, got %d", fakeEng.lastSID)
	}
	wav := rec.Body.Bytes()
	if len(wav) != 44+6*2 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid wav output: len=%d header=%q", len(wav), string(wav[:min(len(wav), 12)]))
	}
	if sr := binary.LittleEndian.Uint32(wav[24:28]); sr != 24000 {
		t.Fatalf("expected wav sampleRate=24000, got %d", sr)
	}

	// Test reusing an existing AI Provider via cloud_provider_id
	deadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"quota exceeded"}}`, http.StatusTooManyRequests)
	}))
	defer deadServer.Close()
	_, createdProv, err := aiprovider.UpsertProvider(context.Background(), st, aiprovider.ProviderPatch{
		Name:     "Test Gateway",
		Protocol: "openai",
		BaseURL:  deadServer.URL + "/v1",
	})
	if err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	_, err = SaveTTSConfig(context.Background(), st, TTSConfig{
		Engine:          TTSEngineAuto,
		CloudProviderID: createdProv.ID,
		CloudModel:      "tts-1",
	})
	if err != nil {
		t.Fatalf("SaveTTSConfig: %v", err)
	}

	// Auto mode: cloud returns 429 -> seamlessly falls back to local Kokoro engine!
	fbReq := httptest.NewRequest(http.MethodPost, "/api/v1/audio/tts", strings.NewReader(`{"text":"云端失败自动降级本地","voice":"female"}`))
	fbReq.Header.Set("Authorization", "Bearer test-secret")
	fbRec := httptest.NewRecorder()
	svc.ServeHTTP(fbRec, fbReq)
	if fbRec.Code != http.StatusOK || fbRec.Header().Get("X-Astrorder-TTS-Engine") != "local" {
		t.Fatalf("expected graceful fallback to local, got code=%d engine=%q body=%s", fbRec.Code, fbRec.Header().Get("X-Astrorder-TTS-Engine"), fbRec.Body.String())
	}

	// Explicit engine="cloud" override surfaces the upstream error directly for settings diagnostics
	expReq := httptest.NewRequest(http.MethodPost, "/api/v1/audio/tts", strings.NewReader(`{"text":"测试显式报错","engine":"cloud"}`))
	expReq.Header.Set("Authorization", "Bearer test-secret")
	expRec := httptest.NewRecorder()
	svc.ServeHTTP(expRec, expReq)
	if expRec.Code != http.StatusInternalServerError || !strings.Contains(expRec.Body.String(), "quota exceeded") {
		t.Fatalf("expected explicit cloud error surfaced, got code=%d body=%s", expRec.Code, expRec.Body.String())
	}
}

func TestCuratedVoicesAndDefaultGenderResolution(t *testing.T) {
	voices := CuratedLocalTTSVoices()
	if len(voices) != 100 {
		t.Fatalf("expected all 100 Mandarin Kokoro voices (55 female + 45 male), got %d", len(voices))
	}
	bySID := make(map[int]string, len(voices))
	for _, v := range voices {
		if _, dup := bySID[v.SID]; dup {
			t.Fatalf("duplicate SID %d in CuratedLocalTTSVoices", v.SID)
		}
		bySID[v.SID] = v.Name
	}
	want := map[int]string{
		3:   "zf_001",
		4:   "zf_002",
		5:   "zf_003",
		7:   "zf_005",
		8:   "zf_006",
		10:  "zf_008",
		12:  "zf_018",
		15:  "zf_022",
		20:  "zf_028",
		31:  "zf_048",
		56:  "zf_094",
		58:  "zm_009",
		59:  "zm_010",
		64:  "zm_015",
		66:  "zm_020",
		69:  "zm_030",
		102: "zm_100",
	}
	for sid, token := range want {
		name, ok := bySID[sid]
		if !ok || !strings.Contains(name, token) {
			t.Fatalf("expected sid=%d to match %q, got %q (ok=%v)", sid, token, name, ok)
		}
	}

	cfg := TTSConfig{LocalFemaleSID: 12, LocalMaleSID: 66, DefaultVoice: "male"}
	if got := resolveLocalSpeakerID("auto", cfg); got != 66 {
		t.Fatalf("expected auto with DefaultVoice=male to resolve sid=66, got %d", got)
	}
	if got := resolveLocalSpeakerID("female", cfg); got != 12 {
		t.Fatalf("expected female to resolve sid=12, got %d", got)
	}
	if got := resolveLocalSpeakerID("kokoro:58", cfg); got != 58 {
		t.Fatalf("expected explicit kokoro:58 to resolve sid=58, got %d", got)
	}
}

func TestEncodeFloat32SamplesToWAV_DSPCleansDCAndPeaks(t *testing.T) {
	const sr = 24000
	const n = 4800 // 200ms clip
	samples := make([]float32, n)
	for i := 0; i < n; i++ {
		// Sine wave + severe +0.03 DC offset (matching raw Kokoro output)
		phase := 2.0 * 3.141592653589793 * 220.0 * float64(i) / float64(sr)
		samples[i] = float32(0.03 + 0.25*float64(sinApprox(phase)))
	}
	wav := encodeFloat32SamplesToWAV(samples, sr)
	if len(wav) != 44+n*2 {
		t.Fatalf("unexpected wav length: %d", len(wav))
	}
	pcm := make([]int16, n)
	var sum float64
	var maxAbs int
	for i := 0; i < n; i++ {
		v := int16(binary.LittleEndian.Uint16(wav[44+i*2 : 44+i*2+2]))
		pcm[i] = v
		sum += float64(v) / 32768.0
		if a := int(v); a < 0 {
			if -a > maxAbs {
				maxAbs = -a
			}
		} else if a > maxAbs {
			maxAbs = a
		}
	}
	meanDC := sum / float64(n)
	if meanDC > 0.003 || meanDC < -0.003 {
		t.Fatalf("expected DC offset removed (<0.003), got %.5f", meanDC)
	}
	if pcm[0] != 0 || pcm[n-1] != 0 {
		t.Fatalf("expected clickless zero endpoints, got first=%d last=%d", pcm[0], pcm[n-1])
	}
	if maxAbs >= 32760 {
		t.Fatalf("expected zero clipping headroom, got maxAbs=%d", maxAbs)
	}
}

func sinApprox(x float64) float64 {
	// Reduce to [-pi, pi]
	const twoPi = 6.283185307179586
	const pi = 3.141592653589793
	for x > pi {
		x -= twoPi
	}
	for x < -pi {
		x += twoPi
	}
	x2 := x * x
	return x * (1 - x2/6 + (x2*x2)/120 - (x2*x2*x2)/5040)
}

func TestLocalTTSManagerPrefersFP32WithLegacyFallback(t *testing.T) {
	ttsDir := t.TempDir()
	legacyDir := filepath.Join(ttsDir, "models", LegacyLocalTTSModelDirName)
	fp32Dir := filepath.Join(ttsDir, "models", LocalTTSModelDirName)
	_ = os.MkdirAll(legacyDir, 0o755)
	for _, f := range []string{"model.int8.onnx", "voices.bin", "tokens.txt"} {
		_ = os.WriteFile(filepath.Join(legacyDir, f), []byte("stub"), 0o644)
	}

	mgr := newLocalTTSManager(Options{TTSDir: ttsDir}, "", context.Background())
	dir, isFP32, ok := mgr.resolveActiveModelDir()
	if !ok || isFP32 || dir != legacyDir {
		t.Fatalf("expected legacy INT8 fallback, got dir=%q isFP32=%v ok=%v", dir, isFP32, ok)
	}

	_ = os.MkdirAll(fp32Dir, 0o755)
	for _, f := range []string{"model.onnx", "voices.bin", "tokens.txt"} {
		_ = os.WriteFile(filepath.Join(fp32Dir, f), []byte("stub"), 0o644)
	}
	dir, isFP32, ok = mgr.resolveActiveModelDir()
	if !ok || !isFP32 || dir != fp32Dir {
		t.Fatalf("expected FP32 model preferred once installed, got dir=%q isFP32=%v ok=%v", dir, isFP32, ok)
	}
}
