package audio

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"github.com/coder/websocket"
)

type companionTestPublisher struct {
	mu     sync.Mutex
	events []string
}

func (p *companionTestPublisher) Publish(_ context.Context, eventType string, _ map[string]any) error {
	p.mu.Lock()
	p.events = append(p.events, eventType)
	p.mu.Unlock()
	return nil
}

func (p *companionTestPublisher) hasEvent(want string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ev := range p.events {
		if ev == want {
			return true
		}
	}
	return false
}

func TestCompanionPCMFrameCodec(t *testing.T) {
	pcm := []byte{1, 2, 3, 4, 5, 6}
	frame := EncodeCompanionPCMFrame(CompanionTrackSystem, 42, pcm)
	track, seq, got, ok := DecodeCompanionPCMFrame(frame)
	if !ok || track != CompanionTrackSystem || seq != 42 || string(got) != string(pcm) {
		t.Fatalf("decoded=(%d, %d, %v, %v)", track, seq, got, ok)
	}
	if _, _, _, ok := DecodeCompanionPCMFrame([]byte{1, 1, 0}); ok {
		t.Fatal("short frame accepted")
	}
	if _, _, _, ok := DecodeCompanionPCMFrame([]byte{9, 1, 0, 0, 0, 1}); ok {
		t.Fatal("wrong version accepted")
	}
	if _, _, _, ok := DecodeCompanionPCMFrame([]byte{1, 9, 0, 0, 0, 1}); ok {
		t.Fatal("wrong track accepted")
	}
}

func synthTonePCM16(seconds float64, amp float64) []byte {
	n := int(seconds * 16000)
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		s := int16(amp * 32767 * math.Sin(2*math.Pi*440*float64(i)/16000))
		buf[i*2] = byte(s)
		buf[i*2+1] = byte(s >> 8)
	}
	return buf
}

func TestAudioCompanionEndToEndMeetingAndSimpleVoiceStreams(t *testing.T) {
	// Fake local ASR server so TranscribePCM succeeds deterministically.
	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"content": "<asr_text>来自公司笔记本的清晰语音"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer asrSrv.Close()

	pub := &companionTestPublisher{}
	authorizer := auth.New(config.Config{
		BrowserSecret:  "test-secret",
		AllowedOrigins: []string{"http://127.0.0.1:30001"},
	}, nil)

	svc, err := NewService(Options{
		Authorizer:  authorizer,
		Publisher:   pub,
		ResourceDir: t.TempDir(),
		HTTPClient:  asrSrv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	// Point R2T2 manager directly at the fake ASR server.
	asrPort := asrSrv.Listener.Addr().(*net.TCPAddr).Port
	svc.plugin.mu.Lock()
	svc.plugin.enabled = true
	svc.plugin.state = "running"
	svc.plugin.port = asrPort
	svc.plugin.mu.Unlock()

	// Create a fake companion binary to test GET /api/v1/audio/companion/download.
	fakeBin := filepath.Join(t.TempDir(), "astrorder-companion.exe")
	if err := os.WriteFile(fakeBin, []byte("MZfake-companion"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTRORDER_COMPANION_BIN", fakeBin)

	httpSrv := httptest.NewServer(svc)
	defer httpSrv.Close()

	// Verify download endpoint requires auth and serves binary when authorized.
	reqUnauth, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/v1/audio/companion/download", nil)
	resUnauth, err := http.DefaultClient.Do(reqUnauth)
	if err != nil || resUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth download, got %v %v", resUnauth, err)
	}
	resUnauth.Body.Close()

	reqDl, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/v1/audio/companion/download", nil)
	reqDl.Header.Set("Authorization", "Bearer test-secret")
	resDl, err := http.DefaultClient.Do(reqDl)
	if err != nil || resDl.StatusCode != http.StatusOK {
		t.Fatalf("download failed: %v %v", resDl, err)
	}
	resDl.Body.Close()

	// Connect simulated company laptop companion via WebSocket.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	compWSURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/audio/companion/ws"
	compConn, _, err := websocket.Dial(ctx, compWSURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer test-secret"}},
	})
	if err != nil {
		t.Fatalf("dial companion ws: %v", err)
	}
	defer compConn.CloseNow()

	helloBytes, _ := json.Marshal(CompanionControlMessage{
		Type:                 "hello",
		ID:                   "comp-laptop-1",
		Name:                 "公司笔记本",
		Hostname:             "LAPTOP-WORK",
		Platform:             "windows",
		Version:              "0.1.29",
		SystemAudioSupported: true,
		MicSupported:         true,
	})
	if err := compConn.Write(ctx, websocket.MessageText, helloBytes); err != nil {
		t.Fatalf("send hello: %v", err)
	}
	_, rawWelcome, err := compConn.Read(ctx)
	if err != nil {
		t.Fatalf("read welcome: %v", err)
	}
	var welcome CompanionControlMessage
	if err := json.Unmarshal(rawWelcome, &welcome); err != nil || welcome.Type != "welcome" || welcome.ID != "comp-laptop-1" {
		t.Fatalf("unexpected welcome: %s", string(rawWelcome))
	}

	// Verify GET /api/v1/audio/companions lists the online laptop.
	reqList, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/v1/audio/companions", nil)
	reqList.Header.Set("Authorization", "Bearer test-secret")
	resList, err := http.DefaultClient.Do(reqList)
	if err != nil || resList.StatusCode != http.StatusOK {
		t.Fatalf("list companions failed: %v %v", resList, err)
	}
	var listResp struct {
		Companions      []AudioCompanionInfo `json:"companions"`
		BinaryAvailable bool                 `json:"binary_available"`
	}
	if err := json.NewDecoder(resList.Body).Decode(&listResp); err != nil {
		t.Fatal(err)
	}
	resList.Body.Close()
	if !listResp.BinaryAvailable || len(listResp.Companions) != 1 || listResp.Companions[0].Name != "公司笔记本" {
		t.Fatalf("unexpected companions list: %+v", listResp)
	}
	if !pub.hasEvent("audio.companions_changed") {
		t.Fatal("expected audio.companions_changed event on connect")
	}

	// Run simulated companion event loop handling start_capture & stop_capture.
	compStopCh := make(chan struct{})
	go func() {
		defer close(compStopCh)
		for {
			mt, data, rErr := compConn.Read(ctx)
			if rErr != nil {
				return
			}
			if mt != websocket.MessageText {
				continue
			}
			var msg CompanionControlMessage
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "start_capture":
				ack, _ := json.Marshal(CompanionControlMessage{
					Type:          "capture_started",
					CaptureID:     msg.CaptureID,
					CaptureSeq:    msg.CaptureSeq,
					EffectiveMode: msg.Mode,
				})
				_ = compConn.Write(ctx, websocket.MessageText, ack)

				// Stream 0.8s voiced tone + 0.5s silence on requested track(s).
				voicePCM := synthTonePCM16(0.8, 0.25)
				silencePCM := make([]byte, 16000*2/2)
				track := CompanionTrackMic
				if msg.Mode == "system" {
					track = CompanionTrackSystem
				}
				for offset := 0; offset < len(voicePCM); offset += 1024 {
					end := offset + 1024
					if end > len(voicePCM) {
						end = len(voicePCM)
					}
					_ = compConn.Write(ctx, websocket.MessageBinary, EncodeCompanionPCMFrame(track, msg.CaptureSeq, voicePCM[offset:end]))
				}
				for offset := 0; offset < len(silencePCM); offset += 1024 {
					end := offset + 1024
					if end > len(silencePCM) {
						end = len(silencePCM)
					}
					_ = compConn.Write(ctx, websocket.MessageBinary, EncodeCompanionPCMFrame(track, msg.CaptureSeq, silencePCM[offset:end]))
				}
			case "stop_capture":
				ack, _ := json.Marshal(CompanionControlMessage{
					Type:       "capture_stopped",
					CaptureID:  msg.CaptureID,
					CaptureSeq: msg.CaptureSeq,
					Reason:     "requested",
				})
				_ = compConn.Write(ctx, websocket.MessageText, ack)
			}
		}
	}()

	// 1) Test meeting stream (diarize=1&mode=dual&companion_id=comp-laptop-1)
	mtgURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/audio/local-stream?token=test-secret&diarize=1&mode=dual&companion_id=comp-laptop-1"
	mtgConn, _, err := websocket.Dial(ctx, mtgURL, nil)
	if err != nil {
		t.Fatalf("dial meeting stream: %v", err)
	}

	gotReady := false
	gotSegment := false
	gotLevel := false
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			_, data, rErr := mtgConn.Read(ctx)
			if rErr != nil {
				return
			}
			var ev map[string]any
			if json.Unmarshal(data, &ev) != nil {
				continue
			}
			switch ev["type"] {
			case "ready":
				if ev["companion_id"] == "comp-laptop-1" && ev["companion_name"] == "公司笔记本" {
					gotReady = true
				}
			case "level":
				gotLevel = true
				if gotSegment {
					_ = mtgConn.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`))
				}
			case "segment":
				if strings.Contains(ev["text"].(string), "来自公司笔记本的清晰语音") {
					gotSegment = true
					if gotLevel {
						_ = mtgConn.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`))
					}
				}
			case "done":
				return
			}
		}
	}()
	<-readDone
	mtgConn.CloseNow()
	if !gotReady || !gotSegment || !gotLevel {
		t.Fatalf("meeting stream incomplete: ready=%v segment=%v level=%v", gotReady, gotSegment, gotLevel)
	}

	// 2) Test simple voice input dictation stream (mode=mic&companion_id=comp-laptop-1)
	voiceURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/audio/local-stream?token=test-secret&mode=mic&companion_id=comp-laptop-1"
	voiceConn, _, err := websocket.Dial(ctx, voiceURL, nil)
	if err != nil {
		t.Fatalf("dial voice stream: %v", err)
	}

	gotVoiceReady := false
	gotVoiceDone := ""
	voiceDoneCh := make(chan struct{})
	go func() {
		defer close(voiceDoneCh)
		for {
			_, data, rErr := voiceConn.Read(ctx)
			if rErr != nil {
				return
			}
			var ev map[string]any
			if json.Unmarshal(data, &ev) != nil {
				continue
			}
			switch ev["type"] {
			case "ready":
				gotVoiceReady = ev["companion_id"] == "comp-laptop-1"
			case "transcript":
				_ = voiceConn.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`))
			case "done":
				gotVoiceDone, _ = ev["text"].(string)
				return
			}
		}
	}()
	<-voiceDoneCh
	voiceConn.CloseNow()
	if !gotVoiceReady || !strings.Contains(gotVoiceDone, "来自公司笔记本的清晰语音") {
		t.Fatalf("simple voice stream failed: ready=%v done=%q", gotVoiceReady, gotVoiceDone)
	}

	compConn.Close(websocket.StatusNormalClosure, "test done")
	<-compStopCh
}
