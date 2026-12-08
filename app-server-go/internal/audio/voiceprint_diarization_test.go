package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	"github.com/coder/websocket"
)

func synthSinePCM16(freqHz float64, durationSec float64, amp float64) []byte {
	n := int(float64(VADSampleRate) * durationSec)
	out := make([]byte, n*2)
	for i := 0; i < n; i++ {
		val := amp * math.Sin(2*math.Pi*freqHz*float64(i)/float64(VADSampleRate))
		s := int16(val * 32767)
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(s))
	}
	return out
}

func synthSilencePCM16(durationSec float64) []byte {
	return make([]byte, int(float64(VADSampleRate)*durationSec)*2)
}

// mockVoiceprintEngine derives deterministic 8-dim embeddings from dominant tone frequency
// (zero-crossing rate bucket), allowing realistic multi-speaker clustering tests without DLLs.
type mockVoiceprintEngine struct {
	vadCalls int
}

func (m *mockVoiceprintEngine) NewVAD(opts VADConfig) (VADSession, error) {
	m.vadCalls++
	return NewAdaptiveVAD(opts), nil
}

func (m *mockVoiceprintEngine) EmbeddingDim() int { return 8 }

func (m *mockVoiceprintEngine) Close() {}

func (m *mockVoiceprintEngine) ExtractEmbedding(pcm16 []byte) ([]float32, error) {
	_, zcr := analyzePCM16Frame(pcm16)
	// Map ZCR to distinct orthogonal-ish speaker basis vectors:
	// ~200Hz -> zcr ~0.025 (speaker A)
	// ~600Hz -> zcr ~0.075 (speaker B)
	// ~1400Hz -> zcr ~0.175 (speaker C)
	vec := make([]float32, 8)
	switch {
	case zcr < 0.05:
		vec[0], vec[1], vec[2] = 0.92, 0.25, 0.10
	case zcr < 0.12:
		vec[3], vec[4], vec[5] = 0.90, 0.30, 0.12
	default:
		vec[6], vec[7], vec[1] = 0.94, 0.22, 0.08
	}
	return L2Normalize(vec), nil
}

func TestAdaptiveVADSegmentsDistinctUtterances(t *testing.T) {
	vad := NewAdaptiveVAD(VADConfig{
		MinSilenceDuration: 0.50,
		MinSpeechDuration:  0.30,
		MaxSpeechDuration:  10.0,
	})
	defer vad.Close()

	var audio []byte
	audio = append(audio, synthSilencePCM16(0.5)...)
	audio = append(audio, synthSinePCM16(220, 1.2, 0.4)...)
	audio = append(audio, synthSilencePCM16(0.8)...)
	audio = append(audio, synthSinePCM16(620, 1.1, 0.4)...)
	audio = append(audio, synthSilencePCM16(0.8)...)

	var chunks []SpeechChunk
	for off := 0; off < len(audio); off += 2048 {
		end := off + 2048
		if end > len(audio) {
			end = len(audio)
		}
		chunks = append(chunks, vad.AcceptPCM16(audio[off:end])...)
	}
	chunks = append(chunks, vad.Flush()...)

	if len(chunks) != 2 {
		t.Fatalf("expected 2 distinct utterances, got %d", len(chunks))
	}
	if chunks[0].StartSeconds() > 0.7 || chunks[1].StartSeconds() < 2.0 {
		t.Fatalf("unexpected utterance timestamps: seg0=%.2fs seg1=%.2fs", chunks[0].StartSeconds(), chunks[1].StartSeconds())
	}
}

func TestWAVDecoderAndLinearResampler(t *testing.T) {
	// Construct a 48kHz stereo IEEE Float32 WAV (0.5s) -> expect ~8000 samples @ 16kHz mono PCM16.
	const srcRate = 48000
	const channels = 2
	const frames = srcRate / 2
	dataBytes := frames * channels * 4
	buf := new(bytes.Buffer)
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataBytes))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(3)) // IEEE float
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(buf, binary.LittleEndian, uint32(srcRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(srcRate*channels*4))
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels*4))
	_ = binary.Write(buf, binary.LittleEndian, uint16(32))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataBytes))
	for i := 0; i < frames; i++ {
		s := float32(0.5 * math.Sin(2*math.Pi*440*float64(i)/float64(srcRate)))
		_ = binary.Write(buf, binary.LittleEndian, s)
		_ = binary.Write(buf, binary.LittleEndian, s)
	}

	pcm16, err := parseWAVTo16kMonoPCM16(buf.Bytes())
	if err != nil {
		t.Fatalf("parseWAVTo16kMonoPCM16: %v", err)
	}
	gotSamples := len(pcm16) / 2
	if gotSamples < 7950 || gotSamples > 8050 {
		t.Fatalf("expected ~8000 resampled 16kHz samples, got %d", gotSamples)
	}
	if rms := ComputePCM16RMS(pcm16); rms < 0.25 || rms > 0.45 {
		t.Fatalf("unexpected resampled tone RMS: %.3f", rms)
	}
}

func TestDiarizationProfilesClusteringAndMeetingAPIs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "vp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mockEng := &mockVoiceprintEngine{}
	callIdx := 0
	mockLlama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/v1/chat/completions":
			callIdx++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"content": "<asr_text>第" + string(rune('0'+callIdx)) + "段会议发言"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockLlama.Close()

	svc, err := NewService(Options{
		Authorizer:    testAuthenticator(),
		Store:         st,
		ResourceDir:   t.TempDir(),
		VoiceprintDir: t.TempDir(),
		HTTPClient:    mockLlama.Client(),
		VoiceprintLoader: func(string, string, string) (VoiceprintEngine, error) {
			return mockEng, nil
		},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })

	// Inject ready mock engine & ready mock R2T2 port
	svc.voiceprint.mu.Lock()
	svc.voiceprint.enabled = true
	svc.voiceprint.state = "ready"
	svc.voiceprint.engine = mockEng
	svc.voiceprint.mu.Unlock()

	port := mockLlama.Listener.Addr().(*net.TCPAddr).Port
	svc.plugin.mu.Lock()
	svc.plugin.enabled = true
	svc.plugin.state = "running"
	svc.plugin.port = port
	svc.plugin.mu.Unlock()

	// 1. Pre-enroll "张总" (200Hz voice) via multipart audio upload API
	{
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_ = w.WriteField("name", "张总")
		p, _ := w.CreatePart(map[string][]string{
			"Content-Disposition": {`form-data; name="file"; filename="zhang.wav"`},
			"Content-Type":        {"audio/wav"},
		})
		_, _ = p.Write(pcmToWav(synthSinePCM16(200, 1.2, 0.4), 16000, 1, 2))
		_ = w.Close()

		req := httptest.NewRequest(http.MethodPost, "/api/v1/audio/speaker-profiles", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("enroll audio expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
	}

	// 2. Transcribe a multi-speaker WAV via POST /api/v1/audio/transcribe-meeting
	// Speaker A (张总 200Hz) -> silence -> Speaker B (未知 600Hz) -> silence -> Speaker A (200Hz)
	var meetingPCM []byte
	meetingPCM = append(meetingPCM, synthSilencePCM16(0.4)...)
	meetingPCM = append(meetingPCM, synthSinePCM16(200, 1.0, 0.4)...)
	meetingPCM = append(meetingPCM, synthSilencePCM16(0.8)...)
	meetingPCM = append(meetingPCM, synthSinePCM16(600, 1.0, 0.4)...)
	meetingPCM = append(meetingPCM, synthSilencePCM16(0.8)...)
	meetingPCM = append(meetingPCM, synthSinePCM16(200, 1.0, 0.4)...)
	meetingPCM = append(meetingPCM, synthSilencePCM16(0.6)...)

	var transcribeResp MeetingTranscribeResponse
	{
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		p, _ := w.CreatePart(map[string][]string{
			"Content-Disposition": {`form-data; name="file"; filename="sync.wav"`},
			"Content-Type":        {"audio/wav"},
		})
		_, _ = p.Write(pcmToWav(meetingPCM, 16000, 1, 2))
		_ = w.Close()

		req := httptest.NewRequest(http.MethodPost, "/api/v1/audio/transcribe-meeting", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("transcribe-meeting expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &transcribeResp); err != nil {
			t.Fatal(err)
		}
	}

	if len(transcribeResp.Segments) != 3 {
		t.Fatalf("expected 3 VAD segments, got %d: %+v", len(transcribeResp.Segments), transcribeResp.Segments)
	}
	if transcribeResp.Segments[0].Speaker != "张总" || transcribeResp.Segments[2].Speaker != "张总" {
		t.Fatalf("expected segments 0 & 2 matched to 张总, got %+v", transcribeResp.Segments)
	}
	if transcribeResp.Segments[1].Speaker != "说话人 1" || transcribeResp.Segments[1].ClusterID != "spk_1" {
		t.Fatalf("expected segment 1 assigned to 说话人 1 / spk_1, got %+v", transcribeResp.Segments[1])
	}

	// 3. Enroll "说话人 1" from cached session cluster as "李经理"
	{
		payload := `{"name":"李经理","session_id":"` + transcribeResp.SessionID + `","cluster_id":"spk_1"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/audio/speaker-profiles", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("enroll from session expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
	}

	// 4. Verify live diarized WebSocket stream automatically recognizes newly enrolled "李经理"!
	httpSrv := httptest.NewServer(svc.Handler())
	defer httpSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/audio/local-stream?token=test-secret&diarize=1"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.CloseNow()

	_, readyRaw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read ready: %v", err)
	}
	var readyMsg map[string]any
	_ = json.Unmarshal(readyRaw, &readyMsg)
	if readyMsg["type"] != "ready" || readyMsg["voiceprint_ready"] != true || readyMsg["session_id"] == "" {
		t.Fatalf("unexpected diarized ready msg: %+v", readyMsg)
	}

	// Stream "李经理" (600Hz) speech + trailing silence
	streamAudio := append(synthSilencePCM16(0.3), synthSinePCM16(600, 1.0, 0.4)...)
	streamAudio = append(streamAudio, synthSilencePCM16(0.8)...)
	for off := 0; off < len(streamAudio); off += 4096 {
		end := off + 4096
		if end > len(streamAudio) {
			end = len(streamAudio)
		}
		if err := conn.Write(ctx, websocket.MessageBinary, streamAudio[off:end]); err != nil {
			t.Fatalf("write binary: %v", err)
		}
	}

	// Expect segment labeled "李经理"
	var gotSegment map[string]any
	for {
		_, msgRaw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read ws msg: %v", err)
		}
		var m map[string]any
		_ = json.Unmarshal(msgRaw, &m)
		if m["type"] == "segment" {
			gotSegment = m
			break
		}
	}
	if gotSegment["speaker"] != "李经理" {
		t.Fatalf("expected live WS segment recognized as 李经理, got %+v", gotSegment)
	}

	// Send stop -> expect speakers_refined + done
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`)); err != nil {
		t.Fatalf("write stop: %v", err)
	}
	sawRefined := false
	sawDone := false
	for !sawDone {
		_, msgRaw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read stop drain: %v", err)
		}
		var m map[string]any
		_ = json.Unmarshal(msgRaw, &m)
		switch m["type"] {
		case "speakers_refined":
			sawRefined = true
		case "done":
			sawDone = true
		}
	}
	if !sawRefined {
		t.Fatalf("expected speakers_refined event before done")
	}

	// 5. Verify profile list, rename, and delete endpoints
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/audio/speaker-profiles", nil)
	listReq.Header.Set("Authorization", "Bearer test-secret")
	listRec := httptest.NewRecorder()
	svc.ServeHTTP(listRec, listReq)
	var listOut struct {
		Items []SpeakerProfileSummary `json:"items"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listOut)
	if len(listOut.Items) != 2 {
		t.Fatalf("expected 2 enrolled profiles, got %d", len(listOut.Items))
	}

	targetID := listOut.Items[0].ID
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/audio/speaker-profiles", strings.NewReader(`{"id":"`+targetID+`","name":"李总"}`))
	patchReq.Header.Set("Authorization", "Bearer test-secret")
	patchRec := httptest.NewRecorder()
	svc.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), "李总") {
		t.Fatalf("rename profile failed: %d %s", patchRec.Code, patchRec.Body.String())
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/audio/speaker-profiles?id="+targetID, nil)
	delReq.Header.Set("Authorization", "Bearer test-secret")
	delRec := httptest.NewRecorder()
	svc.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete profile failed: %d %s", delRec.Code, delRec.Body.String())
	}
}
