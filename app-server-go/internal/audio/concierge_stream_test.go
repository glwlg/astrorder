package audio

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type stubVoiceprintEngine struct {
	emb []float32
	err error
}

func (s *stubVoiceprintEngine) NewVAD(opts VADConfig) (VADSession, error) {
	return NewAdaptiveVAD(opts), nil
}

func (s *stubVoiceprintEngine) ExtractEmbedding(pcm16 []byte) ([]float32, error) {
	if s.err != nil {
		return nil, s.err
	}
	return L2Normalize(s.emb), nil
}

func (s *stubVoiceprintEngine) EmbeddingDim() int { return len(s.emb) }
func (s *stubVoiceprintEngine) Close()            {}

func TestResolveOwnerVoiceprint(t *testing.T) {
	profiles := []SpeakerProfile{
		{ID: "vp_colleague", Name: "张三", Embedding: L2Normalize([]float32{0, 1, 0})},
		{ID: "vp_owner", Name: "郭路伟", Embedding: L2Normalize([]float32{1, 0, 0})},
	}

	if got := resolveOwnerVoiceprint(profiles, "vp_owner", ""); got == nil || got.ID != "vp_owner" {
		t.Fatalf("expected explicit ID match vp_owner, got %+v", got)
	}
	if got := resolveOwnerVoiceprint(profiles, "", "郭路伟"); got == nil || got.ID != "vp_owner" {
		t.Fatalf("expected ownerName match vp_owner, got %+v", got)
	}

	selfProfiles := []SpeakerProfile{
		{ID: "vp_other", Name: "李四", Embedding: L2Normalize([]float32{0, 1, 0})},
		{ID: "vp_self", Name: "我", Embedding: L2Normalize([]float32{1, 0, 0})},
	}
	if got := resolveOwnerVoiceprint(selfProfiles, "", ""); got == nil || got.ID != "vp_self" {
		t.Fatalf("expected self alias match vp_self, got %+v", got)
	}

	single := []SpeakerProfile{{ID: "vp_only", Name: "唯一声纹", Embedding: L2Normalize([]float32{1, 0, 0})}}
	if got := resolveOwnerVoiceprint(single, "", ""); got == nil || got.ID != "vp_only" {
		t.Fatalf("expected single profile fallback vp_only, got %+v", got)
	}
}

func TestVerifyOwnerVoiceprintGate(t *testing.T) {
	ownerEmb := L2Normalize([]float32{1, 0, 0, 0})
	otherEmb := L2Normalize([]float32{0, 1, 0, 0})
	owner := &SpeakerProfile{ID: "vp_owner", Name: "郭路伟", Embedding: ownerEmb}
	all := []SpeakerProfile{
		*owner,
		{ID: "vp_other", Name: "同事", Embedding: otherEmb},
	}
	pcmOneSec := make([]byte, VADSampleRate*2) // 1.0s PCM16
	pcmShort := make([]byte, VADSampleRate/2)  // 0.25s PCM16
	now := time.Now()

	// 1. Matching owner embedding passes gate
	vpMatch := &VoiceprintManager{
		state:  "ready",
		engine: &stubVoiceprintEngine{emb: []float32{0.96, 0.08, 0.05, 0}},
	}
	res := verifyOwnerVoiceprint(vpMatch, pcmOneSec, owner, all, true, time.Time{}, now)
	if !res.Accepted || !res.OwnerVerified || !res.Gated {
		t.Fatalf("expected matching owner to pass gate, got %+v", res)
	}

	// 1b. Cross-device Bluetooth earbuds (sim ~0.42) also passes calibrated threshold (0.36)
	vpEarbuds := &VoiceprintManager{
		state:  "ready",
		engine: &stubVoiceprintEngine{emb: []float32{0.42, 0.12, 0.89, 0.10}},
	}
	res = verifyOwnerVoiceprint(vpEarbuds, pcmOneSec, owner, all, true, time.Time{}, now)
	if !res.Accepted || !res.OwnerVerified || !res.Gated {
		t.Fatalf("expected cross-device earbuds owner (sim~0.42) to pass gate, got %+v", res)
	}

	// 2. Non-owner / stranger embedding is rejected cleanly
	vpOther := &VoiceprintManager{
		state:  "ready",
		engine: &stubVoiceprintEngine{emb: []float32{0.05, 0.98, 0.02, 0}},
	}
	res = verifyOwnerVoiceprint(vpOther, pcmOneSec, owner, all, true, time.Time{}, now)
	if res.Accepted || res.Reason != "voiceprint_mismatch" || res.MatchedSpeaker != "同事" {
		t.Fatalf("expected non-owner rejection matched to 同事, got %+v", res)
	}

	// 3. Short unverified blip is skipped unless within recent owner followup window
	res = verifyOwnerVoiceprint(vpMatch, pcmShort, owner, all, true, time.Time{}, now)
	if res.Accepted || res.Reason != "too_short_unverified" {
		t.Fatalf("expected cold short blip rejected, got %+v", res)
	}
	res = verifyOwnerVoiceprint(vpMatch, pcmShort, owner, all, true, now.Add(-2*time.Second), now)
	if !res.Accepted || !res.OwnerVerified || res.Reason != "short_followup" {
		t.Fatalf("expected warm short followup accepted, got %+v", res)
	}

	// 4. Graceful pass-through when voiceprint engine not ready or gate disabled
	vpOff := &VoiceprintManager{state: "disabled"}
	res = verifyOwnerVoiceprint(vpOff, pcmOneSec, owner, all, true, time.Time{}, now)
	if !res.Accepted || res.Gated {
		t.Fatalf("expected ungated fallback when voiceprint engine disabled, got %+v", res)
	}

	// Sanity check unused context import is not needed
	_ = context.Background()
}

func TestClaimNativeConciergeStreamEvictsPreviousAndMeetingPreempts(t *testing.T) {
	svc := &Service{
		activeStreams: make(map[int]context.CancelFunc),
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	release1 := svc.claimNativeConciergeStream(ctx1, cancel1)
	done1 := make(chan struct{})
	go func() {
		<-ctx1.Done()
		time.Sleep(25 * time.Millisecond)
		release1()
		close(done1)
	}()

	// Claiming a second native concierge stream must cancel the first and wait
	// until the first has released its native WASAPI capture slot.
	ctx2, cancel2 := context.WithCancel(context.Background())
	release2 := svc.claimNativeConciergeStream(ctx2, cancel2)
	select {
	case <-done1:
	default:
		t.Fatal("expected second native concierge claim to wait for first stream release")
	}
	if ctx1.Err() == nil {
		t.Fatal("expected first native concierge stream context to be cancelled")
	}

	// Starting a meeting stream must immediately preempt the active native concierge mic.
	_, cancelMeeting := context.WithCancel(context.Background())
	_, unregisterMeeting := svc.registerMeetingStream(cancelMeeting)
	if ctx2.Err() == nil {
		t.Fatal("expected meeting stream registration to cancel active native concierge stream")
	}
	release2()
	unregisterMeeting()
}

func dialConciergeVoiceTestStream(t *testing.T, svc *Service, query string) (*websocket.Conn, <-chan struct{}, func()) {
	t.Helper()
	handlerDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			close(handlerDone)
			return
		}
		defer func() {
			_ = conn.CloseNow()
			close(handlerDone)
		}()
		svc.handleConciergeVoiceStream(conn, r)
	}))
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/audio/local-stream?mode=concierge"
	if query != "" {
		wsURL += "&" + query
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		srv.Close()
		t.Fatalf("websocket.Dial: %v", err)
	}
	cleanup := func() {
		_ = conn.CloseNow()
		select {
		case <-handlerDone:
		case <-time.After(3 * time.Second):
			t.Error("handleConciergeVoiceStream did not exit cleanly")
		}
		srv.Close()
	}
	return conn, handlerDone, cleanup
}

func readWSMessageOfTypes(t *testing.T, conn *websocket.Conn, wantTypes ...string) map[string]any {
	t.Helper()
	want := make(map[string]bool, len(wantTypes))
	for _, tp := range wantTypes {
		want[tp] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("expected WS message of types %v, got read err: %v", wantTypes, err)
		}
		var msg map[string]any
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		tp, _ := msg["type"].(string)
		if want[tp] {
			return msg
		}
	}
}

func waitWSClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, _, err := conn.Read(ctx)
		if err != nil {
			return
		}
	}
}

// NS-04: Verify handleConciergeVoiceStream handles nil plugin, nil voiceprint,
// and nil speakerProfiles cleanly without panicking.
func TestConciergeVoiceStreamNilDependenciesNoPanic(t *testing.T) {
	// 1. s.plugin == nil -> sends structured error frame and closes WS cleanly without panic.
	svcNilPlugin := &Service{
		activeStreams: make(map[int]context.CancelFunc),
	}
	conn1, done1, cleanup1 := dialConciergeVoiceTestStream(t, svcNilPlugin, "capture=browser")
	errMsg := readWSMessageOfTypes(t, conn1, "error")
	if errMsg["code"] != "asr_unavailable" {
		t.Fatalf("expected error code asr_unavailable, got %+v", errMsg)
	}
	waitWSClosed(t, conn1)
	select {
	case <-done1:
	case <-time.After(3 * time.Second):
		t.Fatal("expected handler to exit immediately when plugin is nil")
	}
	cleanup1()

	// 2. s.plugin != nil, but s.voiceprint == nil and s.speakerProfiles == nil ->
	//    falls back to adaptive VAD, serves ready, accepts control/binary frames, and stops cleanly.
	mgr, err := newLocalR2T2Manager(Options{ResourceDir: t.TempDir()}, context.Background())
	if err != nil {
		t.Fatalf("newLocalR2T2Manager: %v", err)
	}
	svcNoVP := &Service{
		plugin:        mgr,
		activeStreams: make(map[int]context.CancelFunc),
	}
	conn2, done2, cleanup2 := dialConciergeVoiceTestStream(t, svcNoVP, "capture=browser")
	defer cleanup2()

	ready := readWSMessageOfTypes(t, conn2, "ready")
	if ready["vad_engine"] != "adaptive" || ready["voiceprint_ready"] != false || ready["voiceprint_gated"] != false {
		t.Fatalf("unexpected ready frame with nil voiceprint/speakerProfiles: %+v", ready)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Exercise binary PCM frame + control commands with nil voiceprint & speakerProfiles.
	if err := conn2.Write(ctx, websocket.MessageBinary, make([]byte, 640)); err != nil {
		t.Fatalf("write binary PCM: %v", err)
	}
	for _, ctrl := range []string{
		`{"type":"mute","muted":true}`,
		`{"type":"set_gate","enabled":true}`,
		`{"type":"enroll_last"}`,
		`{"type":"stop"}`,
	} {
		if err := conn2.Write(ctx, websocket.MessageText, []byte(ctrl)); err != nil {
			t.Fatalf("write ctrl %s: %v", ctrl, err)
		}
	}
	_ = readWSMessageOfTypes(t, conn2, "done")
	waitWSClosed(t, conn2)
	select {
	case <-done2:
	case <-time.After(3 * time.Second):
		t.Fatal("expected handler to exit cleanly on stop")
	}
}

// NS-04: Verify native WASAPI capture startup failure and mid-stream disconnect
// notify the frontend with an error frame and exit listening cleanly (no zombie state).
func TestConciergeVoiceStreamNativeCaptureFailureAndDisconnect(t *testing.T) {
	origCapture := startConciergeNativeCapture
	t.Cleanup(func() { startConciergeNativeCapture = origCapture })

	mgr, err := newLocalR2T2Manager(Options{ResourceDir: t.TempDir()}, context.Background())
	if err != nil {
		t.Fatalf("newLocalR2T2Manager: %v", err)
	}
	svc := &Service{
		plugin:        mgr,
		activeStreams: make(map[int]context.CancelFunc),
	}

	// 1. Startup failure (ErrNoCaptureDevice) -> sends error frame immediately & exits (no fake ready/zombie state).
	startConciergeNativeCapture = func(_ context.Context, _ bool, _ func([]byte)) (<-chan error, error) {
		return nil, ErrNoCaptureDevice
	}
	conn1, done1, cleanup1 := dialConciergeVoiceTestStream(t, svc, "capture=native")
	errMsg1 := readWSMessageOfTypes(t, conn1, "error")
	if errMsg1["code"] != "no_native_mic" || errMsg1["mic_available"] != false {
		t.Fatalf("expected no_native_mic error frame on startup failure, got %+v", errMsg1)
	}
	waitWSClosed(t, conn1)
	select {
	case <-done1:
	case <-time.After(3 * time.Second):
		t.Fatal("expected handler to exit immediately on capture startup failure")
	}
	cleanup1()

	// 2. Mid-stream WASAPI device invalidation -> emits error(capture_lost) and exits listening cleanly!
	capDone := make(chan error, 1)
	startConciergeNativeCapture = func(ctx context.Context, _ bool, onPCM func([]byte)) (<-chan error, error) {
		onPCM(make([]byte, 320))
		return capDone, nil
	}
	conn2, done2, cleanup2 := dialConciergeVoiceTestStream(t, svc, "capture=native")
	defer cleanup2()

	ready := readWSMessageOfTypes(t, conn2, "ready")
	if ready["capture_mode"] != "native" || ready["mic_available"] != true {
		t.Fatalf("expected ready native capture, got %+v", ready)
	}

	// Simulate Bluetooth headset disconnect / AUDCLNT_E_DEVICE_INVALIDATED.
	capDone <- errors.New("WASAPI GetBuffer failed: 0x88890004")
	close(capDone)

	errMsg2 := readWSMessageOfTypes(t, conn2, "error")
	if errMsg2["code"] != "capture_lost" || errMsg2["mic_available"] != false {
		t.Fatalf("expected capture_lost error frame on mid-stream disconnect, got %+v", errMsg2)
	}
	if msgStr, _ := errMsg2["message"].(string); !strings.Contains(msgStr, "麦克风连接已断开") {
		t.Fatalf("expected descriptive Chinese disconnect message, got %q", msgStr)
	}
	waitWSClosed(t, conn2)
	select {
	case <-done2:
	case <-time.After(3 * time.Second):
		t.Fatal("zombie state: handleConciergeVoiceStream did not exit after WASAPI capture loss")
	}

	// 3. Normal client stop during native capture -> clean done without spurious capture_lost error.
	startConciergeNativeCapture = func(ctx context.Context, _ bool, _ func([]byte)) (<-chan error, error) {
		ch := make(chan error, 1)
		go func() {
			<-ctx.Done()
			ch <- nil
			close(ch)
		}()
		return ch, nil
	}
	conn3, done3, cleanup3 := dialConciergeVoiceTestStream(t, svc, "capture=native")
	defer cleanup3()
	_ = readWSMessageOfTypes(t, conn3, "ready")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn3.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`)); err != nil {
		t.Fatalf("write stop: %v", err)
	}
	got := readWSMessageOfTypes(t, conn3, "done", "error")
	if got["type"] != "done" {
		t.Fatalf("expected clean done on client stop, got %+v", got)
	}
	waitWSClosed(t, conn3)
	select {
	case <-done3:
	case <-time.After(3 * time.Second):
		t.Fatal("expected clean exit on client stop")
	}
}
