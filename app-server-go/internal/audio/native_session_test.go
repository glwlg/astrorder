package audio

import (
	"context"
	"encoding/binary"
	"math"
	"sync"
	"testing"
	"time"
)

type fakeNativePublisher struct {
	mu     sync.Mutex
	events []string
	data   []map[string]any
}

func (p *fakeNativePublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, eventType)
	p.data = append(p.data, data)
	return nil
}

func (p *fakeNativePublisher) hasEvent(typ string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.events {
		if e == typ {
			return true
		}
	}
	return false
}

func makeSpeechPCM16(samples int, amp float64) []byte {
	buf := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		v := int16(amp * 32767.0 * math.Sin(2*math.Pi*440*float64(i)/float64(VADSampleRate)))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
	}
	return buf
}

func TestNativeRecordingLifecyclePauseResumeBookmarkAndStop(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	mgr := newNativeRecordingManager(svc)
	var captureCalls int
	var mu sync.Mutex
	mgr.captureFn = func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		mu.Lock()
		captureCalls++
		mu.Unlock()
		done := make(chan error, 1)
		go func() {
			defer close(done)
			if loopback {
				// Emit 0.6s of voiced audio then 0.5s silence so AdaptiveVAD segments cleanly
				speech := makeSpeechPCM16(VADSampleRate/20, 0.35)
				silence := make([]byte, (VADSampleRate/20)*2)
				for i := 0; i < 14; i++ {
					onPCM(speech)
					time.Sleep(5 * time.Millisecond)
				}
				for i := 0; i < 12; i++ {
					onPCM(silence)
					time.Sleep(5 * time.Millisecond)
				}
			}
			<-ctx.Done()
		}()
		return done, nil
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) {
		return "原生 WASAPI 会议录音测试成功", nil
	}
	svc.nativeRec = mgr

	// 1. Start dual recording
	st, err := mgr.Start(NativeRecordingStartRequest{Mode: "dual", Title: "周会测试"})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if st.State != "recording" || st.EffectiveMode != "dual" || st.Title != "周会测试" {
		t.Fatalf("unexpected start status: %+v", st)
	}

	// Wait for transcribed segment to arrive
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur := mgr.Status()
		if cur.SegmentCount > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if cur := mgr.Status(); cur.SegmentCount == 0 || cur.Segments[0].Text != "原生 WASAPI 会议录音测试成功" {
		t.Fatalf("expected transcribed segment, got %+v", cur)
	}

	// 2. Pause -> Resume -> Bookmark
	paused, err := mgr.Pause()
	if err != nil || paused.State != "paused" {
		t.Fatalf("Pause failed: err=%v st=%+v", err, paused)
	}
	resumed, err := mgr.Resume()
	if err != nil || resumed.State != "recording" {
		t.Fatalf("Resume failed: err=%v st=%+v", err, resumed)
	}
	if _, err := mgr.Bookmark(); err != nil {
		t.Fatalf("Bookmark failed: %v", err)
	}

	// 3. Stop finalizes cleanly and transitions to idle with Completed=true
	stopped, err := mgr.Stop()
	if err != nil || stopped.State != "idle" || !stopped.Completed || stopped.SegmentCount == 0 {
		t.Fatalf("Stop failed: err=%v st=%+v", err, stopped)
	}
	if !pub.hasEvent("audio.native_recording.state") || !pub.hasEvent("audio.native_recording.segment") {
		t.Fatalf("expected state and segment events published, got %v", pub.events)
	}
}

func TestNativeDictationStartAndStop(t *testing.T) {
	mgr := newNativeRecordingManager(nil)
	mgr.captureFn = func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		if loopback {
			t.Errorf("dictation must capture microphone (loopback=false)")
		}
		done := make(chan error, 1)
		go func() {
			defer close(done)
			onPCM(makeSpeechPCM16(VADSampleRate/2, 0.3))
			<-ctx.Done()
		}()
		return done, nil
	}
	mgr.transcribeFn = func(_ context.Context, pcm []byte) (string, error) {
		if len(pcm) == 0 {
			t.Errorf("expected captured PCM bytes")
		}
		return "打开今天的工作待办", nil
	}

	if err := mgr.StartDictation(); err != nil {
		t.Fatalf("StartDictation: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	text, dur, err := mgr.StopDictation(context.Background())
	if err != nil || text != "打开今天的工作待办" || dur <= 0 {
		t.Fatalf("StopDictation: text=%q dur=%v err=%v", text, dur, err)
	}
}

func TestNativeRecordingAutoSelectsOnlineCompanionAndDictation(t *testing.T) {
	mgr := newNativeRecordingManager(nil)
	mgr.captureFn = func(_ context.Context, _ bool, _ func(pcm16 []byte)) (<-chan error, error) {
		return nil, ErrNoCaptureDevice
	}
	mgr.listCompanionsFn = func() []AudioCompanionInfo {
		return []AudioCompanionInfo{
			{
				ID:                   "comp-laptop-1",
				Name:                 "Luwei-TP",
				SystemAudioSupported: true,
				MicSupported:         true,
			},
		}
	}
	var startedID, startedMode string
	mgr.startCompanionFn = func(ctx context.Context, companionID, mode string, onPCM func(track byte, pcm []byte)) (CompanionCaptureResult, error) {
		startedID = companionID
		startedMode = mode
		done := make(chan error, 1)
		go func() {
			defer close(done)
			onPCM(CompanionTrackMic, makeSpeechPCM16(VADSampleRate/2, 0.35))
			<-ctx.Done()
		}()
		return CompanionCaptureResult{
			CompanionID:   companionID,
			CompanionName: "Luwei-TP",
			EffectiveMode: mode,
			Done:          done,
		}, nil
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) {
		return "远程麦克风转写成功", nil
	}

	st, err := mgr.Start(NativeRecordingStartRequest{Mode: "dual"})
	if err != nil {
		t.Fatalf("Start with online companion failed: %v", err)
	}
	if st.CompanionID != "comp-laptop-1" || st.CompanionName != "Luwei-TP" || st.EffectiveMode != "dual" {
		t.Fatalf("expected auto-selected companion Luwei-TP, got %+v", st)
	}
	if startedID != "comp-laptop-1" || startedMode != "dual" {
		t.Fatalf("unexpected companion capture call: id=%q mode=%q", startedID, startedMode)
	}
	if _, err := mgr.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}

	// Dictation also automatically uses online remote companion when local desktop has no mic.
	if err := mgr.StartDictation(); err != nil {
		t.Fatalf("StartDictation via companion failed: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	text, _, err := mgr.StopDictation(context.Background())
	if err != nil || text != "远程麦克风转写成功" {
		t.Fatalf("StopDictation via companion = (%q, %v)", text, err)
	}
}

func TestNativeRecordingAutoAssignsCanonicalMeetingIDAndAutoPersists(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	var persistMu sync.Mutex
	var persistSnapshots []NativeRecordingStatus
	var finalizedCalls int
	svc.SetNativeRecordingPersistHook(func(_ context.Context, st NativeRecordingStatus, finalized bool) error {
		persistMu.Lock()
		defer persistMu.Unlock()
		persistSnapshots = append(persistSnapshots, st)
		if finalized {
			finalizedCalls++
		}
		return nil
	})

	mgr := newNativeRecordingManager(svc)
	mgr.persistInterval = 40 * time.Millisecond
	mgr.captureFn = func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		done := make(chan error, 1)
		go func() {
			defer close(done)
			if loopback {
				speech := makeSpeechPCM16(VADSampleRate/20, 0.35)
				silence := make([]byte, (VADSampleRate/20)*2)
				for i := 0; i < 14; i++ {
					onPCM(speech)
					time.Sleep(4 * time.Millisecond)
				}
				for i := 0; i < 12; i++ {
					onPCM(silence)
					time.Sleep(4 * time.Millisecond)
				}
			}
			<-ctx.Done()
		}()
		return done, nil
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) {
		return "后端自动绑定唯一会议ID并定时落盘", nil
	}
	svc.nativeRec = mgr

	// Start with EMPTY MeetingID (simulating global Ctrl+Alt+R hotkey from outside Meetings page).
	st, err := mgr.Start(NativeRecordingStartRequest{Mode: "system"})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if st.MeetingID == "" {
		t.Fatalf("expected backend to auto-assign a canonical MeetingID on Start, got empty")
	}

	// Wait for periodic auto-persist to run while recording is still active.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		persistMu.Lock()
		n := len(persistSnapshots)
		persistMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	persistMu.Lock()
	liveCount := len(persistSnapshots)
	persistMu.Unlock()
	if liveCount == 0 {
		t.Fatalf("expected periodic backend auto-persist to run during active recording")
	}

	stopped, err := mgr.Stop()
	if err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if stopped.MeetingID != st.MeetingID {
		t.Fatalf("expected Stop MeetingID=%q to match Start MeetingID=%q", stopped.MeetingID, st.MeetingID)
	}

	persistMu.Lock()
	defer persistMu.Unlock()
	if finalizedCalls != 1 {
		t.Fatalf("expected exactly 1 finalized backend persist call on Stop, got %d", finalizedCalls)
	}
	for i, snap := range persistSnapshots {
		if snap.MeetingID != st.MeetingID {
			t.Fatalf("persist snapshot[%d] had MeetingID=%q, want canonical %q", i, snap.MeetingID, st.MeetingID)
		}
		if len(snap.Segments) == 0 {
			t.Fatalf("persist snapshot[%d] should never persist empty segments", i)
		}
	}
}
