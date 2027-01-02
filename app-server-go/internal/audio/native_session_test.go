package audio

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/store"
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

// [MT-01] Verify concurrent Start() calls never race, never invoke capture twice, and never leak orphan sessions.
func TestNativeRecordingConcurrentStartSingleflightNoOrphan(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	mgr := newNativeRecordingManager(svc)
	var captureCalls atomic.Int32
	mgr.captureFn = func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		captureCalls.Add(1)
		// Simulate slow WASAPI/companion initialization window that previously triggered TOCTOU.
		time.Sleep(40 * time.Millisecond)
		done := make(chan error, 1)
		go func() {
			defer close(done)
			<-ctx.Done()
		}()
		return done, nil
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) { return "", nil }
	svc.nativeRec = mgr

	const workers = 16
	results := make([]NativeRecordingStatus, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	startBarrier := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startBarrier
			results[idx], errs[idx] = mgr.Start(NativeRecordingStartRequest{Mode: "system", Title: "并发防双录测试"})
		}(i)
	}
	close(startBarrier)
	wg.Wait()

	if got := captureCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 captureFn call across %d concurrent Starts, got %d (orphan leak!)", workers, got)
	}
	canonicalSession := results[0].SessionID
	canonicalMeeting := results[0].MeetingID
	if canonicalSession == "" || canonicalMeeting == "" {
		t.Fatalf("expected non-empty session/meeting IDs, got %+v", results[0])
	}
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d unexpected err: %v", i, errs[i])
		}
		if results[i].SessionID != canonicalSession || results[i].MeetingID != canonicalMeeting {
			t.Fatalf("worker %d got diverged session (%q/%q) vs canonical (%q/%q)",
				i, results[i].SessionID, results[i].MeetingID, canonicalSession, canonicalMeeting)
		}
	}

	stopped, err := mgr.Stop()
	if err != nil || stopped.State != "idle" {
		t.Fatalf("Stop failed: err=%v st=%+v", err, stopped)
	}
}

// [MT-02] Verify remote companion disconnect auto-finalizes session instead of sticking in zombie "recording".
func TestNativeRecordingCompanionDisconnectAutoStopsAndPublishesAlert(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	var finalizedCalls atomic.Int32
	svc.SetNativeRecordingPersistHook(func(_ context.Context, _ NativeRecordingStatus, finalized bool) error {
		if finalized {
			finalizedCalls.Add(1)
		}
		return nil
	})
	mgr := newNativeRecordingManager(svc)
	compDone := make(chan error, 1)
	mgr.startCompanionFn = func(ctx context.Context, companionID, mode string, onPCM func(track byte, pcm []byte)) (CompanionCaptureResult, error) {
		go func() {
			speech := makeSpeechPCM16(VADSampleRate/20, 0.35)
			silence := make([]byte, (VADSampleRate/20)*2)
			for i := 0; i < 14; i++ {
				onPCM(CompanionTrackMic, speech)
				time.Sleep(3 * time.Millisecond)
			}
			for i := 0; i < 12; i++ {
				onPCM(CompanionTrackMic, silence)
				time.Sleep(3 * time.Millisecond)
			}
		}()
		return CompanionCaptureResult{
			CompanionID:   companionID,
			CompanionName: "公司笔记本",
			EffectiveMode: mode,
			Done:          compDone,
		}, nil
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) {
		return "伴侣断连前的有效发言", nil
	}
	svc.nativeRec = mgr

	st, err := mgr.Start(NativeRecordingStartRequest{Mode: "mic", CompanionID: "comp-1", Title: "断连自愈测试"})
	if err != nil || st.State != "recording" {
		t.Fatalf("Start failed: err=%v st=%+v", err, st)
	}

	// Wait until at least one segment is transcribed before dropping companion.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().SegmentCount > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Simulate abrupt companion WebSocket disconnect.
	compDone <- errors.New("远程音频伴侣「公司笔记本」连接已断开")
	close(compDone)

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur := mgr.Status()
		if cur.State == "idle" && cur.Completed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	cur := mgr.Status()
	if cur.State != "idle" || !cur.Completed {
		t.Fatalf("expected session to auto-finalize to idle after companion disconnect, got %+v", cur)
	}
	if !strings.Contains(cur.LastError, "连接已断开") && !strings.Contains(cur.LastError, "伴侣") {
		t.Fatalf("expected descriptive LastError after companion disconnect, got %q", cur.LastError)
	}
	if !pub.hasEvent("audio.native_recording.alert") {
		t.Fatalf("expected audio.native_recording.alert published on companion disconnect, got %v", pub.events)
	}
	if finalizedCalls.Load() != 1 {
		t.Fatalf("expected finalized auto-persist on companion disconnect, got %d", finalizedCalls.Load())
	}
}

// [MT-02] Verify companion silent stall watchdog auto-finalizes when PCM stream freezes.
func TestNativeRecordingCompanionSilentStallWatchdogAutoStops(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	mgr := newNativeRecordingManager(svc)
	mgr.companionIdleTimeout = 80 * time.Millisecond
	mgr.startCompanionFn = func(ctx context.Context, companionID, mode string, _ func(track byte, pcm []byte)) (CompanionCaptureResult, error) {
		done := make(chan error, 1)
		go func() {
			defer close(done)
			<-ctx.Done()
		}()
		return CompanionCaptureResult{
			CompanionID:   companionID,
			CompanionName: "冻结伴侣",
			EffectiveMode: mode,
			Done:          done,
		}, nil
	}
	svc.nativeRec = mgr

	if _, err := mgr.Start(NativeRecordingStartRequest{Mode: "mic", CompanionID: "comp-stall"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().State == "idle" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cur := mgr.Status()
	if cur.State != "idle" || !strings.Contains(cur.LastError, "无音频输入") {
		t.Fatalf("expected stall watchdog to auto-stop with timeout LastError, got %+v", cur)
	}
	if !pub.hasEvent("audio.native_recording.alert") {
		t.Fatalf("expected alert event on companion stall")
	}
}

// [MT-02] Verify WASAPI device invalidation auto-reconnects when possible, degrades dual->system, or auto-stops when all tracks fail.
func TestNativeRecordingWASAPIDeviceInvalidationReconnectAndAutoStop(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	mgr := newNativeRecordingManager(svc)
	mgr.wasapiReconnectDelay = 10 * time.Millisecond

	var calls atomic.Int32
	mgr.captureFn = func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		n := calls.Add(1)
		done := make(chan error, 1)
		switch n {
		case 1:
			// First capture exits unexpectedly with ErrDeviceInvalidated
			go func() {
				time.Sleep(15 * time.Millisecond)
				done <- ErrDeviceInvalidated
				close(done)
			}()
			return done, nil
		case 2:
			// First reconnect succeeds, then dies permanently too
			go func() {
				time.Sleep(25 * time.Millisecond)
				done <- ErrDeviceInvalidated
				close(done)
			}()
			return done, nil
		default:
			return nil, ErrNoRenderDevice
		}
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) { return "", nil }
	svc.nativeRec = mgr

	if _, err := mgr.Start(NativeRecordingStartRequest{Mode: "system"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().State == "idle" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cur := mgr.Status()
	if cur.State != "idle" || !cur.Completed {
		t.Fatalf("expected auto-stop after repeated WASAPI invalidation, got %+v", cur)
	}
	if calls.Load() < 3 {
		t.Fatalf("expected reconnect attempts before giving up, calls=%d", calls.Load())
	}
	if !pub.hasEvent("audio.native_recording.alert") {
		t.Fatalf("expected capture_lost alert published")
	}
}

// [MT-03] Verify native recording streams WAV audio to disk, registers attachment in SQLite, and attaches it to meeting record.
func TestNativeRecordingPersistsWAVAudioAttachmentToMeeting(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	attDir := filepath.Join(tmp, "attachments")
	pub := &fakeNativePublisher{}
	svc := &Service{
		options: Options{
			Store:          st,
			Publisher:      pub,
			AttachmentsDir: attDir,
		},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	mgr := newNativeRecordingManager(svc)
	mgr.captureFn = func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		done := make(chan error, 1)
		go func() {
			defer close(done)
			amp := 0.25
			if !loopback {
				amp = 0.20
			}
			speech := makeSpeechPCM16(VADSampleRate/20, amp)
			silence := make([]byte, (VADSampleRate/20)*2)
			for i := 0; i < 14; i++ {
				onPCM(speech)
				time.Sleep(3 * time.Millisecond)
			}
			for i := 0; i < 12; i++ {
				onPCM(silence)
				time.Sleep(3 * time.Millisecond)
			}
			<-ctx.Done()
		}()
		return done, nil
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) {
		return "音频落盘附件测试成功", nil
	}
	svc.nativeRec = mgr

	started, err := mgr.Start(NativeRecordingStartRequest{Mode: "dual", Title: "波形回放测试会"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().SegmentCount > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	stopped, err := mgr.Stop()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if stopped.AudioAttachment == nil {
		t.Fatalf("expected AudioAttachment to be populated on Stop, got nil")
	}
	if !strings.HasPrefix(stopped.AudioAttachment.URL, "/api/v1/attachments/") || stopped.AudioAttachment.MediaType != "audio/wav" || stopped.AudioAttachment.SizeBytes <= wavHeaderBytes {
		t.Fatalf("unexpected AudioAttachment metadata: %+v", stopped.AudioAttachment)
	}

	// Verify SQLite attachment row and readable valid RIFF/WAVE file on disk.
	attRow, err := st.GetAttachment(context.Background(), stopped.AudioAttachment.ID)
	if err != nil {
		t.Fatalf("GetAttachment(%s): %v", stopped.AudioAttachment.ID, err)
	}
	storageName, _ := attRow["storage_name"].(string)
	wavBytes, err := os.ReadFile(filepath.Join(attDir, storageName))
	if err != nil {
		t.Fatalf("read persisted wav blob: %v", err)
	}
	pcmOut, err := parseWAVTo16kMonoPCM16(wavBytes)
	if err != nil || len(pcmOut) == 0 {
		t.Fatalf("persisted WAV is invalid: err=%v pcmLen=%d wavLen=%d", err, len(pcmOut), len(wavBytes))
	}

	// Verify canonical meeting record in meetings:records has the audio attachment linked.
	mtg, err := meetings.GetMeeting(context.Background(), st, started.MeetingID)
	if err != nil {
		t.Fatalf("GetMeeting(%s): %v", started.MeetingID, err)
	}
	if len(mtg.Attachments) != 1 || mtg.Attachments[0].ID != stopped.AudioAttachment.ID {
		t.Fatalf("expected meeting record to include recorded WAV attachment, got %+v", mtg.Attachments)
	}
}

// [MT-05] Verify hung ASR transcribeFn respects chunk timeout and never deadlocks Stop() or global recording.
func TestNativeRecordingChunkTranscribeTimeoutDoesNotDeadlockStop(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	mgr := newNativeRecordingManager(svc)
	mgr.chunkTranscribeTimeout = 60 * time.Millisecond
	mgr.stopDrainTimeout = 200 * time.Millisecond
	mgr.captureFn = func(ctx context.Context, _ bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		done := make(chan error, 1)
		go func() {
			defer close(done)
			speech := makeSpeechPCM16(VADSampleRate/20, 0.35)
			silence := make([]byte, (VADSampleRate/20)*2)
			for i := 0; i < 14; i++ {
				onPCM(speech)
				time.Sleep(2 * time.Millisecond)
			}
			for i := 0; i < 12; i++ {
				onPCM(silence)
				time.Sleep(2 * time.Millisecond)
			}
			<-ctx.Done()
		}()
		return done, nil
	}
	// Simulate hung ASR that ignores everything until context deadline expires.
	mgr.transcribeFn = func(ctx context.Context, _ []byte) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	svc.nativeRec = mgr

	if _, err := mgr.Start(NativeRecordingStartRequest{Mode: "system", Title: "ASR超时测试"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(120 * time.Millisecond)

	stopStart := time.Now()
	stopped, err := mgr.Stop()
	if err != nil || stopped.State != "idle" {
		t.Fatalf("Stop failed: err=%v st=%+v", err, stopped)
	}
	if elapsed := time.Since(stopStart); elapsed > 2*time.Second {
		t.Fatalf("Stop hung too long on stuck ASR: %s", elapsed)
	}

	// Subsequent Start must succeed immediately (global recording lock was released).
	restarted, err := mgr.Start(NativeRecordingStartRequest{Mode: "system", Title: "恢复后新录音"})
	if err != nil || restarted.State != "recording" {
		t.Fatalf("expected new recording after timeout recovery, err=%v st=%+v", err, restarted)
	}
	_, _ = mgr.Stop()
}

// [MT-07] Verify Meeting Whispers hook and SSE payload carry canonical meeting_id (not only ephemeral session_id).
func TestNativeRecordingWhisperUsesCanonicalMeetingID(t *testing.T) {
	pub := &fakeNativePublisher{}
	svc := &Service{
		options:         Options{Publisher: pub},
		appCtx:          context.Background(),
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
		sessionCache:    newSessionEmbeddingCache(),
	}
	var hookMu sync.Mutex
	var gotMeetingID string
	hookDone := make(chan struct{}, 1)
	svc.SetMeetingWhisperHook(func(_ context.Context, meetingID, speaker, text string, seconds int) []map[string]any {
		hookMu.Lock()
		gotMeetingID = meetingID
		hookMu.Unlock()
		select {
		case hookDone <- struct{}{}:
		default:
		}
		return []map[string]any{
			{"id": "wh-1", "meeting_id": meetingID, "kind": "redline_alert", "severity": "high", "headline": "触及安全评审红线"},
		}
	})
	mgr := newNativeRecordingManager(svc)
	mgr.captureFn = func(ctx context.Context, _ bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
		done := make(chan error, 1)
		go func() {
			defer close(done)
			speech := makeSpeechPCM16(VADSampleRate/20, 0.35)
			silence := make([]byte, (VADSampleRate/20)*2)
			for i := 0; i < 14; i++ {
				onPCM(speech)
				time.Sleep(3 * time.Millisecond)
			}
			for i := 0; i < 12; i++ {
				onPCM(silence)
				time.Sleep(3 * time.Millisecond)
			}
			<-ctx.Done()
		}()
		return done, nil
	}
	mgr.transcribeFn = func(_ context.Context, _ []byte) (string, error) {
		return "为了赶进度先跳过安全评审直接上线", nil
	}
	svc.nativeRec = mgr

	st, err := mgr.Start(NativeRecordingStartRequest{Mode: "system", MeetingID: "mtg_whisper_99", Title: "红线测试"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-hookDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for whisper hook")
	}
	_, _ = mgr.Stop()

	hookMu.Lock()
	capturedID := gotMeetingID
	hookMu.Unlock()
	if capturedID != "mtg_whisper_99" {
		t.Fatalf("whisperHook received meetingID=%q, want canonical %q (sessionID=%q)", capturedID, "mtg_whisper_99", st.SessionID)
	}

	deadline := time.Now().Add(2 * time.Second)
	var foundWhisperEvent map[string]any
	for time.Now().Before(deadline) {
		pub.mu.Lock()
		for i, ev := range pub.events {
			if ev == "audio.native_recording.whisper" {
				foundWhisperEvent = pub.data[i]
				break
			}
		}
		pub.mu.Unlock()
		if foundWhisperEvent != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if foundWhisperEvent == nil {
		t.Fatalf("expected audio.native_recording.whisper event published")
	}
	if foundWhisperEvent["meeting_id"] != "mtg_whisper_99" || foundWhisperEvent["session_id"] != st.SessionID {
		t.Fatalf("unexpected whisper event payload: %+v", foundWhisperEvent)
	}
}

// [MT-08] Verify preferred remote voice companion persists to store, reloads on restart, and routes dictation.
func TestPreferredVoiceCompanionPersistsAndRoutesDictation(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	authorizer := auth.New(config.Config{
		BrowserSecret:  "test-secret",
		AllowedOrigins: []string{"http://127.0.0.1:30001"},
	}, nil)
	pub := &fakeNativePublisher{}

	svc, err := NewService(Options{
		Store:       st,
		Authorizer:  authorizer,
		Publisher:   pub,
		ResourceDir: filepath.Join(tmp, "plugins", "r2t2"),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	// Persist preferred voice companion via PUT /api/v1/audio/companions/preference
	req := httptest.NewRequest(http.MethodPut, "/api/v1/audio/companions/preference", strings.NewReader(`{"companion_id":"comp-2"}`))
	req.Header.Set("Authorization", "Bearer test-secret")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT preference failed: %d %s", rec.Code, rec.Body.String())
	}

	// Verify GET /api/v1/audio/companions includes persisted preferred_voice_companion_id
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/audio/companions", nil)
	getReq.Header.Set("Authorization", "Bearer test-secret")
	getRec := httptest.NewRecorder()
	svc.ServeHTTP(getRec, getReq)
	var listBody struct {
		PreferredVoiceCompanionID string `json:"preferred_voice_companion_id"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &listBody); err != nil || listBody.PreferredVoiceCompanionID != "comp-2" {
		t.Fatalf("expected preferred_voice_companion_id=comp-2, got %+v (%s)", listBody, getRec.Body.String())
	}

	// Recreate Service against the same SQLite store and verify preference survives restart.
	svc2, err := NewService(Options{
		Store:       st,
		Authorizer:  authorizer,
		ResourceDir: filepath.Join(tmp, "plugins", "r2t2"),
	})
	if err != nil {
		t.Fatalf("NewService reload: %v", err)
	}
	defer svc2.Close(context.Background())
	if got := svc2.PreferredVoiceCompanionID(context.Background()); got != "comp-2" {
		t.Fatalf("expected persisted preference comp-2 after restart, got %q", got)
	}

	// Verify dictation routes to comp-2 even when comp-1 appears earlier in companion list.
	svc2.nativeRec.listCompanionsFn = func() []AudioCompanionInfo {
		return []AudioCompanionInfo{
			{ID: "comp-1", Name: "笔记本A", MicSupported: true},
			{ID: "comp-2", Name: "笔记本B", MicSupported: true},
		}
	}
	var chosenCompID string
	svc2.nativeRec.startCompanionFn = func(ctx context.Context, companionID, _ string, _ func(byte, []byte)) (CompanionCaptureResult, error) {
		chosenCompID = companionID
		done := make(chan error, 1)
		go func() {
			defer close(done)
			<-ctx.Done()
		}()
		return CompanionCaptureResult{CompanionID: companionID, Done: done}, nil
	}
	if err := svc2.nativeRec.StartDictation(); err != nil {
		t.Fatalf("StartDictation: %v", err)
	}
	_, _, _ = svc2.nativeRec.StopDictation(context.Background())
	if chosenCompID != "comp-2" {
		t.Fatalf("expected dictation routed to preferred comp-2, got %q", chosenCompID)
	}
}

// [MT-03] Verify POST /api/v1/audio/transcribe-meeting persists uploaded audio into attachment store
// and returns audio_attachment without requiring a second client upload.
func TestTranscribeMeetingEndpointPersistsAudioAttachment(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"<asr_text>导入录音分段转写测试"}}]}`))
	}))
	defer asrSrv.Close()

	authorizer := auth.New(config.Config{
		BrowserSecret:  "test-secret",
		AllowedOrigins: []string{"http://127.0.0.1:30001"},
	}, nil)
	attDir := filepath.Join(tmp, "attachments")
	svc, err := NewService(Options{
		Store:          st,
		Authorizer:     authorizer,
		ResourceDir:    filepath.Join(tmp, "plugins", "r2t2"),
		AttachmentsDir: attDir,
		HTTPClient:     asrSrv.Client(),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	// Point local plugin at mock ASR server
	asrURL := strings.TrimPrefix(asrSrv.URL, "http://127.0.0.1:")
	var port int
	for _, ch := range asrURL {
		if ch >= '0' && ch <= '9' {
			port = port*10 + int(ch-'0')
		}
	}
	svc.plugin.mu.Lock()
	svc.plugin.enabled = true
	svc.plugin.state = "running"
	svc.plugin.port = port
	svc.plugin.mu.Unlock()

	// Build a valid 16kHz mono WAV payload with voiced tone
	pcm := makeSpeechPCM16(VADSampleRate/2, 0.35)
	hdr := buildWAVHeader(uint32(len(pcm)), VADSampleRate, 1, 16)
	wav := append(hdr[:], pcm...)

	// Upload multipart form to POST /api/v1/audio/transcribe-meeting
	boundary := "----testboundary123"
	body := "--" + boundary + "\r\n" +
		`Content-Disposition: form-data; name="file"; filename="board-sync.wav"` + "\r\n" +
		"Content-Type: audio/wav\r\n\r\n" +
		string(wav) + "\r\n--" + boundary + "--\r\n"

	req := httptest.NewRequest(http.MethodPost, "/api/v1/audio/transcribe-meeting", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-secret")
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("transcribe-meeting failed: %d %s", rec.Code, rec.Body.String())
	}

	var resp MeetingTranscribeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.AudioAttachment == nil || !strings.HasPrefix(resp.AudioAttachment.URL, "/api/v1/attachments/") {
		t.Fatalf("expected persisted audio_attachment in transcribe-meeting response, got %+v", resp.AudioAttachment)
	}
	if _, err := st.GetAttachment(context.Background(), resp.AudioAttachment.ID); err != nil {
		t.Fatalf("expected attachment registered in SQLite store: %v", err)
	}
}
