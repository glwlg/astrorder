package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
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

func TestLiveStreamMidMeetingEnrollAndRenameHotReload(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "vp_live.db"))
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
					{"message": map[string]string{"content": "<asr_text>实时发言段落"}},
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

	httpSrv := httptest.NewServer(svc.Handler())
	defer httpSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/audio/local-stream?token=test-secret&diarize=1"
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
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
	sessionID, _ := readyMsg["session_id"].(string)
	if sessionID == "" {
		t.Fatalf("missing session_id in ready: %+v", readyMsg)
	}

	streamTone := func(freqHz float64) map[string]any {
		pcm := append(synthSilencePCM16(0.25), synthSinePCM16(freqHz, 1.8, 0.4)...)
		pcm = append(pcm, synthSilencePCM16(0.6)...)
		for off := 0; off < len(pcm); off += 4096 {
			end := off + 4096
			if end > len(pcm) {
				end = len(pcm)
			}
			if err := conn.Write(ctx, websocket.MessageBinary, pcm[off:end]); err != nil {
				t.Fatalf("write binary: %v", err)
			}
		}
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("read segment: %v", err)
			}
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			if m["type"] == "segment" {
				return m
			}
		}
	}

	// 1. Unknown Speaker A (600Hz) -> arrives as 说话人 1 / spk_1
	seg1 := streamTone(600)
	if seg1["speaker"] != "说话人 1" || seg1["cluster_id"] != "spk_1" {
		t.Fatalf("expected seg1 to be 说话人 1 / spk_1, got %+v", seg1)
	}

	// 2. Mid-meeting enroll spk_1 as "马总" via HTTP API (while WS stays open!)
	{
		payload := `{"name":"马总","session_id":"` + sessionID + `","cluster_id":"spk_1","segment_id":"` + seg1["segment_id"].(string) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/audio/speaker-profiles", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("mid-meeting enroll expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
	}

	// 3. Immediately stream Speaker A again on the SAME open WS -> MUST be recognized as "马总"!
	seg2 := streamTone(600)
	if seg2["speaker"] != "马总" || seg2["profile_id"] == "" {
		t.Fatalf("expected hot-reloaded seg2 recognized as 马总 with profile_id, got %+v", seg2)
	}

	// 4. Stream Speaker B (1400Hz) -> arrives as 说话人 2 / spk_2
	seg3 := streamTone(1400)
	if seg3["speaker"] != "说话人 2" || seg3["cluster_id"] != "spk_2" {
		t.Fatalf("expected seg3 to be 说话人 2 / spk_2, got %+v", seg3)
	}

	// 5. Rename spk_2 to "张辉" over WS control message WITHOUT enrolling to voiceprint DB
	renameMsg := `{"type":"rename_cluster","cluster_id":"spk_2","segment_id":"` + seg3["segment_id"].(string) + `","speaker":"张辉","apply_to_all":true}`
	if err := conn.Write(ctx, websocket.MessageText, []byte(renameMsg)); err != nil {
		t.Fatalf("write rename_cluster: %v", err)
	}

	// 6. Stream Speaker B again -> MUST immediately carry "张辉"!
	seg4 := streamTone(1400)
	if seg4["speaker"] != "张辉" {
		t.Fatalf("expected renamed cluster seg4 to be 张辉, got %+v", seg4)
	}

	// 7. Stop recording -> RefineAll MUST preserve both "马总" and "张辉"!
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`)); err != nil {
		t.Fatalf("write stop: %v", err)
	}
	var refinedAssignments []SpeakerRefinement
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read stop drain: %v", err)
		}
		var m struct {
			Type        string              `json:"type"`
			Assignments []SpeakerRefinement `json:"assignments"`
		}
		_ = json.Unmarshal(raw, &m)
		if m.Type == "speakers_refined" {
			refinedAssignments = m.Assignments
		} else if m.Type == "done" {
			break
		}
	}
	bySeg := make(map[string]SpeakerRefinement, len(refinedAssignments))
	for _, a := range refinedAssignments {
		bySeg[a.SegmentID] = a
	}
	if bySeg[seg1["segment_id"].(string)].Speaker != "马总" || bySeg[seg2["segment_id"].(string)].Speaker != "马总" {
		t.Fatalf("expected refined seg1/seg2 to stay 马总, got %+v", refinedAssignments)
	}
	if bySeg[seg3["segment_id"].(string)].Speaker != "张辉" || bySeg[seg4["segment_id"].(string)].Speaker != "张辉" {
		t.Fatalf("expected refined seg3/seg4 to stay 张辉, got %+v", refinedAssignments)
	}
}

func TestVoiceprintCollisionGuardAndCoherenceLookup(t *testing.T) {
	ctx := context.Background()
	ps := newSpeakerProfileStore(nil)
	embA := L2Normalize([]float32{0.92, 0.25, 0.10, 0, 0, 0, 0, 0})
	embNearA := L2Normalize([]float32{0.91, 0.27, 0.11, 0.02, 0, 0, 0, 0})
	embB := L2Normalize([]float32{0, 0, 0, 0.90, 0.30, 0.12, 0, 0})

	if _, err := ps.UpsertByName(ctx, "马总", embA, 3); err != nil {
		t.Fatalf("enroll 马总: %v", err)
	}
	// Updating the SAME speaker name must succeed.
	if _, err := ps.UpsertByName(ctx, "马总", embNearA, 2); err != nil {
		t.Fatalf("re-enroll same name 马总 should succeed: %v", err)
	}
	// Enrolling a DIFFERENT name with virtually identical embedding MUST be blocked!
	if _, err := ps.UpsertByName(ctx, "张辉", embNearA, 5); err == nil {
		t.Fatalf("expected collision error when enrolling 张辉 with 马总's embedding")
	}
	// Distinct speaker B succeeds cleanly.
	if _, err := ps.UpsertByName(ctx, "张辉", embB, 2); err != nil {
		t.Fatalf("enroll distinct 张辉: %v", err)
	}

	// Verify SessionEmbeddingCache.Lookup refuses dirty cluster centroid when segment diverges.
	cache := newSessionEmbeddingCache()
	cache.PutCluster("dsess_1", "spk_1", embA, 10)
	cache.PutSegment("dsess_1", "seg_mixed_b", embB)
	gotEmb, gotCount, ok := cache.Lookup("dsess_1", "spk_1", "seg_mixed_b")
	if !ok {
		t.Fatalf("expected lookup hit")
	}
	if gotCount != 1 || CosineSimilarity(gotEmb, embB) < 0.99 {
		t.Fatalf("expected incoherent segment lookup to fall back to pure segment embedding, got count=%d simB=%.3f", gotCount, CosineSimilarity(gotEmb, embB))
	}
}

func TestSpeakerChangeDetectionSplitsBackToBackUtterance(t *testing.T) {
	vp := &VoiceprintManager{
		enabled: true,
		state:   "ready",
		engine:  &mockVoiceprintEngine{},
	}
	diarizer := newMeetingDiarizer("dsess_scd", vp, nil, nil)

	// 1. Back-to-back 2 speakers with ZERO silence (3.0s 200Hz + 3.0s 600Hz = 6.0s)
	mixedPCM := append(synthSinePCM16(200, 3.0, 0.4), synthSinePCM16(600, 3.0, 0.4)...)
	parts := diarizer.SplitChunkBySpeakerChange(SpeechChunk{StartSample: 0, PCM16: mixedPCM})
	if len(parts) != 2 {
		t.Fatalf("expected back-to-back 2-speaker chunk to split into 2 parts, got %d", len(parts))
	}
	a1 := diarizer.AssignUtterance("s1", "", parts[0].StartSeconds(), parts[0].PCM16)
	a2 := diarizer.AssignUtterance("s2", "", parts[1].StartSeconds(), parts[1].PCM16)
	if a1.ClusterID == a2.ClusterID {
		t.Fatalf("expected split sub-chunks to yield distinct speakers, got %+v and %+v", a1, a2)
	}

	// 2. Single-speaker 6.0s chunk must NOT falsely split
	singlePCM := synthSinePCM16(200, 6.0, 0.4)
	sameParts := diarizer.SplitChunkBySpeakerChange(SpeechChunk{StartSample: 0, PCM16: singlePCM})
	if len(sameParts) != 1 {
		t.Fatalf("expected single-speaker 6s chunk to remain 1 chunk, got %d", len(sameParts))
	}
}

func TestDualModeMicDiarizationOfflineAndHybrid(t *testing.T) {
	vp := &VoiceprintManager{
		enabled: true,
		state:   "ready",
		engine:  &mockVoiceprintEngine{},
	}

	// Case A: Offline conference room on default dual mode (system track never active).
	// Mic track MUST run multi-speaker clustering instead of labeling everyone "我".
	offline := newMeetingDiarizer("dsess_offline", vp, nil, nil)
	off1 := offline.AssignUtterance("o1", "mic", 0, synthSinePCM16(200, 2.0, 0.4))
	off2 := offline.AssignUtterance("o2", "mic", 3, synthSinePCM16(600, 2.0, 0.4))
	if off1.Speaker == "我" || off2.Speaker == "我" {
		t.Fatalf("offline dual-mode mic should NOT hardcode 我: got %+v, %+v", off1, off2)
	}
	if off1.ClusterID == off2.ClusterID {
		t.Fatalf("offline dual-mode mic should separate distinct speakers: got %+v, %+v", off1, off2)
	}

	// Case B: Hybrid online call (system track active + enrolled profile + co-located second speaker on mic).
	zhangEmb, _ := vp.ExtractEmbedding(synthSinePCM16(1400, 1.5, 0.4))
	hybrid := newMeetingDiarizer("dsess_hybrid", vp, nil, []SpeakerProfile{
		{ID: "vp_zhang", Name: "张总", Embedding: zhangEmb, SampleCount: 3},
	})
	_ = hybrid.AssignUtterance("sys1", "system", 0, synthSinePCM16(600, 2.0, 0.4))
	me1 := hybrid.AssignUtterance("m1", "mic", 3, synthSinePCM16(200, 2.0, 0.4))
	if me1.Speaker != "我" || me1.ClusterID != "track:mic" {
		t.Fatalf("primary local mic speaker during active system call should be 我, got %+v", me1)
	}
	colleague := hybrid.AssignUtterance("m2", "mic", 6, synthSinePCM16(600, 2.0, 0.4))
	if colleague.Speaker == "我" {
		t.Fatalf("divergent co-located mic speaker should NOT be mislabeled as 我, got %+v", colleague)
	}
	knownOnMic := hybrid.AssignUtterance("m3", "mic", 9, synthSinePCM16(1400, 2.0, 0.4))
	if knownOnMic.Speaker != "张总" || knownOnMic.ProfileID != "vp_zhang" {
		t.Fatalf("enrolled speaker speaking into mic should match 张总, got %+v", knownOnMic)
	}
}

type fixedSequenceVoiceprintEngine struct {
	embs [][]float32
	idx  int
}

func (f *fixedSequenceVoiceprintEngine) NewVAD(opts VADConfig) (VADSession, error) {
	return NewAdaptiveVAD(opts), nil
}
func (f *fixedSequenceVoiceprintEngine) EmbeddingDim() int { return 8 }
func (f *fixedSequenceVoiceprintEngine) Close()            {}
func (f *fixedSequenceVoiceprintEngine) ExtractEmbedding([]byte) ([]float32, error) {
	emb := f.embs[f.idx%len(f.embs)]
	f.idx++
	return L2Normalize(emb), nil
}

func TestAntiBlackHoleOnlineClusteringPreventsDrift(t *testing.T) {
	// Construct vectors with controlled cosines against the current online thresholds
	// (defaultOnlineClusterThreshold=0.50, defaultOnlineCentroidUpdateThresh=0.62):
	// v0 = [1, 0, ...] (Speaker A)
	// vBorder = [0.56, 0.828, ...] (cos(v0, vBorder) ≈ 0.56 -> between 0.50 and 0.62: assigns to spk_1 WITHOUT drifting centroid!)
	// vB = [0.44, 0.898, ...] (cos(v0, vB) ≈ 0.44 < 0.50 -> MUST create spk_2 instead of getting sucked into spk_1!)
	eng := &fixedSequenceVoiceprintEngine{
		embs: [][]float32{
			{1.0, 0.0, 0, 0, 0, 0, 0, 0},
			{0.56, 0.828, 0, 0, 0, 0, 0, 0},
			{0.44, 0.898, 0, 0, 0, 0, 0, 0},
		},
	}
	vp := &VoiceprintManager{enabled: true, state: "ready", engine: eng}
	diarizer := newMeetingDiarizer("dsess_bh", vp, nil, nil)
	pcm := synthSinePCM16(200, 2.0, 0.4)

	a0 := diarizer.AssignUtterance("b0", "", 0, pcm)
	a1 := diarizer.AssignUtterance("b1", "", 3, pcm)
	a2 := diarizer.AssignUtterance("b2", "", 6, pcm)

	if a0.ClusterID != "spk_1" || a1.ClusterID != "spk_1" {
		t.Fatalf("expected b0/b1 in spk_1, got %+v, %+v", a0, a1)
	}
	if a2.ClusterID != "spk_2" {
		t.Fatalf("expected b2 (cos≈0.44 to pure v0) to form spk_2 without black-hole drift, got %+v", a2)
	}
}

// stickyVADMock simulates sherpa-onnx Silero VAD staying continuously triggered during
// a long monologue (never emitting from AcceptPCM16) and resetting its internal start clock on Flush.
type stickyVADMock struct {
	buf      []byte
	inSpeech bool
	flushCnt int
}

func (m *stickyVADMock) AcceptPCM16(pcm []byte) []SpeechChunk {
	m.buf = append(m.buf, pcm...)
	m.inSpeech = true
	return nil
}

func (m *stickyVADMock) Flush() []SpeechChunk {
	m.flushCnt++
	if len(m.buf) == 0 {
		m.inSpeech = false
		return nil
	}
	out := []SpeechChunk{{StartSample: 0, PCM16: append([]byte(nil), m.buf...)}}
	m.buf = m.buf[:0]
	m.inSpeech = false
	return out
}

func (m *stickyVADMock) IsSpeech() bool { return m.inSpeech }
func (m *stickyVADMock) Close()         {}

func TestBoundedVADCutsContinuousMonologueAndRebasesTimestamps(t *testing.T) {
	// Subtest A: 30s nonstop monologue with zero silence -> MUST hard-cut around 13s intervals
	// instead of stalling for minutes, with strictly monotonic timestamps even when inner Flush resets StartSample=0.
	sticky := &stickyVADMock{}
	vad := NewBoundedVAD(sticky, VADConfig{MaxSpeechDuration: 8.0})
	defer vad.Close()

	var emitted []SpeechChunk
	stream30s := synthSinePCM16(300, 30.0, 0.4)
	for off := 0; off < len(stream30s); off += 3200 {
		end := off + 3200
		if end > len(stream30s) {
			end = len(stream30s)
		}
		emitted = append(emitted, vad.AcceptPCM16(stream30s[off:end])...)
	}
	if len(emitted) < 2 {
		t.Fatalf("expected >=2 mid-stream bounded chunks during 30s monologue before final flush, got %d", len(emitted))
	}
	emitted = append(emitted, vad.Flush()...)

	var totalDur float64
	prevStart := -1.0
	for i, ck := range emitted {
		dur := ck.DurationSeconds()
		start := ck.StartSeconds()
		if dur > 14.0 {
			t.Fatalf("chunk %d exceeded hard ceiling: %.2fs", i, dur)
		}
		if start <= prevStart && i > 0 {
			t.Fatalf("chunk %d timestamp not monotonic: prev=%.2fs cur=%.2fs", i, prevStart, start)
		}
		prevStart = start
		totalDur += dur
	}
	if totalDur < 29.5 || totalDur > 30.5 {
		t.Fatalf("expected ~30s total audio preserved across bounded cuts, got %.2fs", totalDur)
	}
	if emitted[1].StartSeconds() < 12.0 || emitted[1].StartSeconds() > 14.0 {
		t.Fatalf("expected 2nd chunk timestamp rebased around ~13s, got %.2fs", emitted[1].StartSeconds())
	}

	// Subtest B: Soft natural breath dip at 9.4s -> cuts cleanly inside [8.0s, 10.5s]
	stickyB := &stickyVADMock{}
	vadB := NewBoundedVAD(stickyB, VADConfig{MaxSpeechDuration: 8.0})
	defer vadB.Close()

	var audioB []byte
	audioB = append(audioB, synthSinePCM16(300, 9.4, 0.4)...)
	audioB = append(audioB, synthSinePCM16(300, 0.2, 0.02)...) // brief breath dip
	audioB = append(audioB, synthSinePCM16(300, 3.0, 0.4)...)

	var softEmitted []SpeechChunk
	for off := 0; off < len(audioB); off += 3200 {
		end := off + 3200
		if end > len(audioB) {
			end = len(audioB)
		}
		softEmitted = append(softEmitted, vadB.AcceptPCM16(audioB[off:end])...)
	}
	if len(softEmitted) != 1 {
		t.Fatalf("expected 1 soft breath-dip cut before final flush, got %d", len(softEmitted))
	}
	if d := softEmitted[0].DurationSeconds(); d < 9.0 || d > 10.2 {
		t.Fatalf("expected soft cut around 9.5s breath dip, got %.2fs", d)
	}
}

func TestSplitOverlongSingleSpeakerChunkCapsMonologueDuration(t *testing.T) {
	vp := &VoiceprintManager{enabled: true, state: "ready", engine: &mockVoiceprintEngine{}}
	diarizer := newMeetingDiarizer("dsess_long", vp, nil, nil)

	pcm35s := synthSinePCM16(200, 35.0, 0.4)
	parts := diarizer.SplitChunkBySpeakerChange(SpeechChunk{StartSample: 0, PCM16: pcm35s})
	if len(parts) < 3 {
		t.Fatalf("expected 35s monologue split into >=3 bounded chunks, got %d", len(parts))
	}
	var total int
	for i, p := range parts {
		if p.DurationSeconds() > maxSubChunkSeconds+0.5 {
			t.Fatalf("part %d exceeded maxSubChunkSeconds: %.2fs", i, p.DurationSeconds())
		}
		total += len(p.PCM16)
	}
	if total != len(pcm35s) {
		t.Fatalf("expected zero lost PCM bytes across splits: got %d want %d", total, len(pcm35s))
	}
}

func TestClearSpeakerExcludesProfileForCurrentMeetingAndSurvivesRefineAll(t *testing.T) {
	vp := &VoiceprintManager{enabled: true, state: "ready", engine: &mockVoiceprintEngine{}}
	pcmA := synthSinePCM16(200, 2.5, 0.4)
	embA, err := vp.ExtractEmbedding(pcmA)
	if err != nil {
		t.Fatal(err)
	}
	profiles := []SpeakerProfile{{ID: "vp_wrong", Name: "误匹配同事", Embedding: embA}}
	diarizer := newMeetingDiarizer("dsess_clear", vp, nil, profiles)

	// 1. First utterance matches the enrolled profile
	a1 := diarizer.AssignUtterance("seg_1", "system", 1.0, pcmA)
	if a1.Speaker != "误匹配同事" || a1.ProfileID != "vp_wrong" {
		t.Fatalf("expected initial profile match, got %+v", a1)
	}

	// 2. User clears speaker across this meeting -> profile suppressed for this meeting only
	diarizer.ClearSpeaker(a1.ClusterID, "seg_1", a1.ProfileID, true)

	// 3. Subsequent utterance from same voice MUST NOT re-match excluded profile
	a2 := diarizer.AssignUtterance("seg_2", "system", 5.0, pcmA)
	if a2.Speaker == "误匹配同事" || a2.ProfileID == "vp_wrong" {
		t.Fatalf("excluded profile should not re-match in same meeting, got %+v", a2)
	}

	// 4. Post-meeting RefineAll MUST NOT restore excluded profile, and turns seg_1/seg_2 into anonymous "说话人 N"
	refined := diarizer.RefineAll()
	if len(refined) != 2 {
		t.Fatalf("expected 2 refined segments, got %+v", refined)
	}
	for _, r := range refined {
		if r.ProfileID == "vp_wrong" || r.Speaker == "误匹配同事" {
			t.Fatalf("RefineAll revived excluded profile: %+v", r)
		}
		if !strings.HasPrefix(r.Speaker, "说话人 ") {
			t.Fatalf("expected anonymous 说话人 N label after clearing profile, got %+v", r)
		}
	}
	if refined[0].Speaker != refined[1].Speaker {
		t.Fatalf("expected seg_1 and seg_2 from same voice to cluster as same anonymous speaker, got %+v", refined)
	}
}

func TestRefineAllAbsorbsNoisyShortSingletons(t *testing.T) {
	diarizer := newMeetingDiarizer("dsess_singletons", nil, nil, nil)
	baseA := L2Normalize([]float32{1, 0, 0, 0, 0, 0, 0, 0})
	baseB := L2Normalize([]float32{0, 1, 0, 0, 0, 0, 0, 0})

	// Add 5 clean utterances each for Speaker A and Speaker B
	for i := 0; i < 5; i++ {
		diarizer.observations = append(diarizer.observations, diarizerObservation{
			SegmentID: fmt.Sprintf("a_%d", i), Track: "system", StartSec: float64(i * 10), DurationSec: 3.0, Embedding: baseA,
		})
		diarizer.observations = append(diarizer.observations, diarizerObservation{
			SegmentID: fmt.Sprintf("b_%d", i), Track: "system", StartSec: float64(i*10 + 5), DurationSec: 3.0, Embedding: baseB,
		})
	}
	// Add 20 noisy short utterances (~0.42 cosine to A or B, which previously exploded into 20 singletons)
	for i := 0; i < 10; i++ {
		noisyA := L2Normalize([]float32{0.44, 0, 0.3, 0.3, float32(i+1) * 0.1, 0.4, 0.4, 0.4})
		noisyB := L2Normalize([]float32{0, 0.44, 0.3, 0.3, 0.4, float32(i+1) * 0.1, 0.4, 0.4})
		diarizer.observations = append(diarizer.observations,
			diarizerObservation{SegmentID: fmt.Sprintf("na_%d", i), Track: "system", StartSec: float64(100 + i*8), DurationSec: 1.4, Embedding: noisyA},
			diarizerObservation{SegmentID: fmt.Sprintf("nb_%d", i), Track: "system", StartSec: float64(104 + i*8), DurationSec: 1.4, Embedding: noisyB},
		)
	}

	refined := diarizer.RefineAll()
	uniq := map[string]int{}
	for _, r := range refined {
		uniq[r.Speaker]++
	}
	if len(uniq) > 3 {
		t.Fatalf("expected noisy short utterances absorbed into core speakers (<=3), got %d speakers: %+v", len(uniq), uniq)
	}
}
