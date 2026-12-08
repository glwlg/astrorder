package audio

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"
)

type mockATVVConn struct {
	info   ATVVDeviceInfo
	caps   ATVVCaps
	events chan ATVVEvent

	mu     sync.Mutex
	writes [][]byte
	closed bool
}

func newMockATVVConn(info ATVVDeviceInfo, caps ATVVCaps) *mockATVVConn {
	return &mockATVVConn{
		info:   info,
		caps:   caps,
		events: make(chan ATVVEvent, 64),
	}
}

func (m *mockATVVConn) Device() ATVVDeviceInfo   { return m.info }
func (m *mockATVVConn) Caps() ATVVCaps           { return m.caps }
func (m *mockATVVConn) Events() <-chan ATVVEvent { return m.events }
func (m *mockATVVConn) WriteTX(payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]byte, len(payload))
	copy(cp, payload)
	m.writes = append(m.writes, cp)
	return nil
}
func (m *mockATVVConn) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		close(m.events)
	}
	return nil
}
func (m *mockATVVConn) Writes() [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]byte, len(m.writes))
	copy(out, m.writes)
	return out
}

type recordingPublisher struct {
	mu     sync.Mutex
	events []publishedEvent
	notify chan publishedEvent
}

type publishedEvent struct {
	eventType string
	data      map[string]any
}

func newRecordingPublisher() *recordingPublisher {
	return &recordingPublisher{notify: make(chan publishedEvent, 32)}
}

func (p *recordingPublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	ev := publishedEvent{eventType: eventType, data: data}
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
	select {
	case p.notify <- ev:
	default:
	}
	return nil
}

func (p *recordingPublisher) waitForState(t *testing.T, want string, timeout time.Duration) publishedEvent {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-p.notify:
			if ev.eventType == "audio.remote_voice" && ev.data["state"] == want {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for audio.remote_voice state=%q", want)
		}
	}
}

func TestBLERemoteVoiceManagerEndToEndFlow(t *testing.T) {
	pub := newRecordingPublisher()
	dev := ATVVDeviceInfo{
		DevicePath: "mock://xiaomi-rc003",
		Name:       "小米蓝牙语音遥控器",
		MAC:        "14:BE:FC:63:DC:CC",
		VID:        "2717",
		PID:        "32B8",
	}
	caps := ATVVCaps{
		MajorVersion:     1,
		MinorVersion:     0,
		CodecsSupported:  atvvCodecADPCM16k,
		InteractionModel: atvvModelHTT,
		BytesPerFrame:    120,
		BytesPerChar:     20,
	}
	conn := newMockATVVConn(dev, caps)

	var transcribedBytes int
	mgr := newBLERemoteVoiceManager(Options{Publisher: pub}, nil, context.Background())
	mgr.supportedFn = func() bool { return true }
	mgr.discoverFn = func() ([]ATVVDeviceInfo, error) { return []ATVVDeviceInfo{dev}, nil }
	mgr.openFn = func(_ context.Context, _ ATVVDeviceInfo) (ATVVConn, error) { return conn, nil }
	mgr.retryWait = 20 * time.Millisecond
	mgr.transcribeFn = func(_ context.Context, pcm []byte) (string, error) {
		transcribedBytes = len(pcm)
		return "打开今天的项目列表", nil
	}
	defer mgr.Close()

	autoSubmit := true
	if err := mgr.SetConfig(true, &autoSubmit, nil); err != nil {
		t.Fatalf("SetConfig(true): %v", err)
	}
	if st := mgr.Status(); st.State != "connected" || st.Profile != bleRemoteProfileAuto || len(st.AvailableProfiles) < 3 {
		t.Fatalf("expected immediate connected state & available profiles after SetConfig(true), got %+v", st)
	}

	pub.waitForState(t, "connected", 2*time.Second)

	// Simulate user pressing Xiaomi remote Voice button: START_SEARCH (0x08)
	conn.events <- ATVVEvent{IsAudio: false, Data: []byte{atvvCtlStartSearch}}
	pub.waitForState(t, "recording", 2*time.Second)

	// Verify host replied with ATVV v1.0 MIC_OPEN [0x0C, 0x00]
	writes := conn.Writes()
	if len(writes) == 0 || !bytes.Equal(writes[0], []byte{0x0C, 0x00}) {
		t.Fatalf("expected MIC_OPEN [0x0C 0x00], got % X", writes)
	}

	// Simulate remote sending AUDIO_START + 20 x 120-byte ADPCM packets (~300ms of 16kHz PCM = 9600 bytes) + AUDIO_STOP
	conn.events <- ATVVEvent{IsAudio: false, Data: []byte{atvvCtlAudioStart, 0x00, 0x02, 0x01}}
	pkt := make([]byte, 120)
	for i := range pkt {
		pkt[i] = 0x24
	}
	for i := 0; i < 20; i++ {
		conn.events <- ATVVEvent{IsAudio: true, Data: pkt}
	}
	conn.events <- ATVVEvent{IsAudio: false, Data: []byte{atvvCtlAudioStop, 0x00}}

	doneEv := pub.waitForState(t, "done", 2*time.Second)
	if doneEv.data["text"] != "打开今天的项目列表" {
		t.Fatalf("done text = %v, want 打开今天的项目列表", doneEv.data["text"])
	}
	if doneEv.data["auto_submit"] != true {
		t.Fatalf("auto_submit = %v, want true", doneEv.data["auto_submit"])
	}
	// 20 pkts * 120 bytes * 4 PCM bytes per ADPCM byte = 9600 bytes
	if transcribedBytes != 9600 {
		t.Fatalf("transcribed PCM bytes = %d, want 9600", transcribedBytes)
	}

	st := mgr.Status()
	if st.State != "connected" || st.LastTranscript != "打开今天的项目列表" || st.ProtocolVersion != "1.0" || st.InteractionModel != "HTT" {
		t.Fatalf("unexpected final status: %+v", st)
	}
}

func TestSelectMatchingATVVDeviceProfiles(t *testing.T) {
	generic := ATVVDeviceInfo{Name: "Google TV 语音遥控器", VID: "18D1", Profile: "generic-atvv"}
	xiaomi := ATVVDeviceInfo{Name: "小米蓝牙语音遥控器", VID: "2717", Profile: "xiaomi-atvv"}

	if got, ok := selectMatchingATVVDevice([]ATVVDeviceInfo{generic, xiaomi}, bleRemoteProfileXiaomiATVV); !ok || got.VID != "2717" {
		t.Fatalf("xiaomi-atvv profile picked %+v (ok=%v), want VID 2717", got, ok)
	}
	if _, ok := selectMatchingATVVDevice([]ATVVDeviceInfo{generic}, bleRemoteProfileXiaomiATVV); ok {
		t.Fatal("xiaomi-atvv profile should not match non-Xiaomi device")
	}
	if got, ok := selectMatchingATVVDevice([]ATVVDeviceInfo{xiaomi, generic}, bleRemoteProfileGenericATVV); !ok || got.VID != "18D1" {
		t.Fatalf("generic-atvv profile picked %+v (ok=%v), want generic device first", got, ok)
	}
	if got, ok := selectMatchingATVVDevice([]ATVVDeviceInfo{generic, xiaomi}, bleRemoteProfileAuto); !ok || got.VID != "18D1" {
		t.Fatalf("auto profile picked %+v (ok=%v), want first available", got, ok)
	}
}
