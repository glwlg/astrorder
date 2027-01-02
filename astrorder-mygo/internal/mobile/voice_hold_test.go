package mobile

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

type voiceTestMockServer struct {
	srv            *httptest.Server
	mu             sync.Mutex
	sentCommands   []api.CommandPayload
	wsBinaryBytes  atomic.Int64
	wsGotCancel    atomic.Bool
	wsGotStop      atomic.Bool
	partialTrigger chan struct{}
	wsFailMessage  string
}

func newVoiceTestMockServer(t *testing.T) *voiceTestMockServer {
	t.Helper()
	m := &voiceTestMockServer{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/ws-ticket":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "voice-tk-1", "expires_in": 60})
		case "/api/v1/commands":
			var body api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.mu.Lock()
			m.sentCommands = append(m.sentCommands, body)
			m.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        "voice-cmd-1",
				SessionID: body.SessionID,
				AgentID:   body.AgentID,
				Action:    body.Action,
				State:     "accepted",
				Text:      body.Text,
			})
		case "/api/v1/audio/local-stream":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			m.mu.Lock()
			failMsg := m.wsFailMessage
			m.mu.Unlock()
			if failMsg != "" {
				payload, _ := json.Marshal(map[string]string{"type": "error", "message": failMsg})
				_ = conn.Write(r.Context(), websocket.MessageText, payload)
				return
			}
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"ready"}`))
			sentPartial := false
			for {
				mt, data, rErr := conn.Read(r.Context())
				if rErr != nil {
					return
				}
				if mt == websocket.MessageBinary {
					m.wsBinaryBytes.Add(int64(len(data)))
					if !sentPartial {
						sentPartial = true
						_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"transcript","text":"帮我查一下今天的日志"}`))
						m.mu.Lock()
						ch := m.partialTrigger
						m.mu.Unlock()
						if ch != nil {
							select {
							case ch <- struct{}{}:
							default:
							}
						}
					}
					continue
				}
				var ctrl map[string]string
				if json.Unmarshal(data, &ctrl) == nil {
					switch ctrl["type"] {
					case "stop":
						m.wsGotStop.Store(true)
						_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"done","text":"帮我查一下今天的日志。"}`))
						return
					case "cancel":
						m.wsGotCancel.Store(true)
						return
					}
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *voiceTestMockServer) armPartial() <-chan struct{} {
	ch := make(chan struct{}, 2)
	m.mu.Lock()
	m.partialTrigger = ch
	m.mu.Unlock()
	return ch
}

func (m *voiceTestMockServer) commandCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sentCommands)
}

func (m *voiceTestMockServer) commands() []api.CommandPayload {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]api.CommandPayload(nil), m.sentCommands...)
}

func installSyntheticPCMFactory(t *testing.T) *atomic.Int32 {
	t.Helper()
	var stopCount atomic.Int32
	restoreCap := setTestVoiceCaptureFactory(func(cb voiceCaptureCallbacks) (func(), error) {
		stopCh := make(chan struct{})
		if cb.onRecording != nil {
			cb.onRecording()
		}
		go func() {
			frame := make([]byte, 3200)
			for i := 0; i < len(frame); i += 2 {
				frame[i] = 0x20
				frame[i+1] = 0x10
			}
			for {
				select {
				case <-stopCh:
					return
				default:
					if cb.onPCM != nil {
						cb.onPCM(frame)
					}
					time.Sleep(15 * time.Millisecond)
				}
			}
		}()
		var once sync.Once
		return func() {
			once.Do(func() {
				stopCount.Add(1)
				close(stopCh)
			})
		}, nil
	})
	t.Cleanup(restoreCap)
	return &stopCount
}

func newVoiceTestHarness(t *testing.T, srv *httptest.Server) (*MobileApp, *ui.Tester) {
	t.Helper()
	ui.TakeTurn(t)
	st := state.NewStore()
	sess := api.Session{
		ID:      "sess-voice",
		AgentID: "agy-1",
		Title:   "语音测试会话",
		Status:  "idle",
	}
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "Antigravity"}},
		Sessions: []api.Session{sess},
	})
	st.SetActiveSession(sess.AgentID, sess.ID)

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok"})
	app.voiceHoldDelay = 120 * time.Millisecond

	tt := ui.NewTester(app.View, 390, 844)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame() // second frame commits element Bounds() for exact midpoint math
	return app, tt
}

func waitForPartial(t *testing.T, ch <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for live streaming transcript (%s)", label)
	}
}

func blurComposerByTappingChatStream(t *testing.T, tt *ui.Tester) {
	t.Helper()
	// Tap center of chat stream area (below header, above composer) to blur TextArea naturally.
	tt.FingerDown(ui.Point{X: 195, Y: 300})
	tt.FingerUp(ui.Point{X: 195, Y: 300})
	tt.Frame()
	tt.Frame()
	if tt.Focused("消息输入框") {
		t.Fatalf("expected composer blurred after tapping chat stream area")
	}
}

func TestMobileVoiceHoldPressStreamSendEditCancel(t *testing.T) {
	mock := newVoiceTestMockServer(t)
	activeCapStop := installSyntheticPCMFactory(t)
	app, tt := newVoiceTestHarness(t, mock.srv)

	// Verify composer TextArea is mounted and ready.
	inputRect, ok := tt.Find("消息输入框")
	if !ok || inputRect.W <= 0 || inputRect.H <= 0 {
		t.Fatalf("expected composer 消息输入框 mounted, ok=%v rect=%+v", ok, inputRect)
	}
	cx := inputRect.X + inputRect.W/2
	cy := inputRect.Y + inputRect.H/2

	// 1. Short finger tap (< 120ms, even with 15px thumb jitter > 12px) on unfocused empty composer
	//    must NOT start voice hold; instead it focuses the composer TextArea so keyboard opens cleanly!
	tt.FingerDown(ui.Point{X: cx, Y: cy})
	tt.FingerMove(ui.Point{X: cx + 15, Y: cy - 4})
	tt.FingerUp(ui.Point{X: cx + 15, Y: cy - 4})
	tt.Frame()
	if active, _, _, _, _ := app.voiceHoldSnapshot(); active {
		t.Fatal("quick tap with slight jitter must not activate voice hold")
	}
	tt.Frame()
	if !tt.Focused("消息输入框") {
		t.Fatal("expected quick tap with slight jitter on empty input box to focus composer TextArea")
	}

	// 2. [P0-7] While composer IS focused and empty (CJK pinyin preedit / native Paste / keyboard re-open),
	//    mob-voice-hold-capture MUST be unmounted so holding/tapping hits TextArea directly and never hijacks!
	tt.FingerDown(ui.Point{X: cx, Y: cy})
	time.Sleep(160 * time.Millisecond)
	tt.Frame()
	if active, _, _, _, _ := app.voiceHoldSnapshot(); active {
		t.Fatal("focused empty composer must NOT be hijacked by voice capture overlay (protects CJK preedit & native Paste)")
	}
	tt.FingerUp(ui.Point{X: cx, Y: cy})
	tt.Frame()
	if !tt.Focused("消息输入框") {
		t.Fatal("expected composer to remain focused when tapped directly while empty")
	}

	// 3. Blur composer -> real FingerDown hold >= 120ms on unfocused empty composer box ->
	//    streams PCM16 -> live partial appears -> FingerUp in draft zone auto-sends!
	blurComposerByTappingChatStream(t, tt)
	partialCh := mock.armPartial()
	tt.FingerDown(ui.Point{X: cx, Y: cy})
	time.Sleep(160 * time.Millisecond)
	waitForPartial(t, partialCh, "draft send")
	tt.Frame()

	if !tt.HasText("帮我查一下今天的日志") || !tt.HasText("松手发送") || !tt.HasText("左上滑取消 · 右上滑编辑") {
		t.Fatalf("expected live voice hold overlay with streaming transcript, texts=%v", tt.Texts())
	}
	if snapDir := os.Getenv("ASTRORDER_SNAPSHOT_DIR"); snapDir != "" {
		_ = os.MkdirAll(snapDir, 0o755)
		if f, err := os.Create(filepath.Join(snapDir, "audit_mobile_voice_hold_overlay.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	tt.FingerUp(ui.Point{X: cx, Y: cy})
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && mock.commandCount() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	cmds := mock.commands()
	if len(cmds) != 1 || cmds[0].Text != "帮我查一下今天的日志。" {
		t.Fatalf("expected auto-submitted voice command, got %+v", cmds)
	}
	if !mock.wsGotStop.Load() || mock.wsBinaryBytes.Load() == 0 {
		t.Fatalf("expected PCM binary bytes and stop frame sent, bytes=%d stop=%v", mock.wsBinaryBytes.Load(), mock.wsGotStop.Load())
	}

	// 4. [P0-2] Real touch pipeline: FingerDown -> hold -> FingerMove past 8pt touchSlop (20pt -> 55pt -> 85pt)
	//    to right half ("edit" zone) -> must NOT prematurely cancelPress/auto-send past 8pt!
	//    FingerUp puts transcript into composerInput without auto-sending!
	partialCh = mock.armPartial()
	tt.FingerDown(ui.Point{X: cx, Y: cy})
	time.Sleep(160 * time.Millisecond)
	waitForPartial(t, partialCh, "edit slide")
	tt.Frame()

	// Cross 8pt touchSlop incrementally up to 85pt on right half (x = 300 > 195).
	tt.FingerMove(ui.Point{X: cx + 10, Y: cy - 16})
	tt.Frame()
	if active, _, _, _, _ := app.voiceHoldSnapshot(); !active {
		t.Fatal("sliding 16pt (> 8pt touchSlop) must NOT cancelPress or end active voice hold")
	}
	tt.FingerMove(ui.Point{X: 280, Y: cy - 55})
	tt.FingerMove(ui.Point{X: 300, Y: cy - 85})
	tt.Frame()
	if !tt.HasText("松手编辑文字") {
		t.Fatalf("expected edit zone label 松手编辑文字 after sliding up-right, texts=%v", tt.Texts())
	}
	if mock.commandCount() != 1 {
		t.Fatalf("sliding past touchSlop must NOT prematurely auto-send, got %d commands", mock.commandCount())
	}
	tt.FingerUp(ui.Point{X: 300, Y: cy - 85})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if app.composerText() == "帮我查一下今天的日志。" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if app.composerText() != "帮我查一下今天的日志。" {
		t.Fatalf("expected transcript placed into composerInput in edit mode, got %q", app.composerText())
	}
	if mock.commandCount() != 1 {
		t.Fatalf("edit mode must NOT auto-submit, got %d commands", mock.commandCount())
	}

	// 5. [P0-2] Real touch pipeline: Clear input, blur composer, FingerDown -> hold ->
	//    FingerMove > 8pt (up 85pt to left half x=80 < 195) -> FingerUp cancels without sending!
	app.setComposerText("")
	tt.Frame()
	blurComposerByTappingChatStream(t, tt)
	mock.wsGotCancel.Store(false)
	partialCh = mock.armPartial()
	tt.FingerDown(ui.Point{X: cx, Y: cy})
	time.Sleep(160 * time.Millisecond)
	waitForPartial(t, partialCh, "cancel slide")
	tt.Frame()

	tt.FingerMove(ui.Point{X: cx - 12, Y: cy - 20})
	tt.FingerMove(ui.Point{X: 80, Y: cy - 85})
	tt.Frame()
	if !tt.HasText("松手取消") {
		t.Fatalf("expected cancel zone label 松手取消 after sliding up-left, texts=%v", tt.Texts())
	}
	tt.FingerUp(ui.Point{X: 80, Y: cy - 85})
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !mock.wsGotCancel.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !mock.wsGotCancel.Load() || strings.TrimSpace(app.composerText()) != "" || mock.commandCount() != 1 {
		t.Fatalf("expected WS cancel and zero extra commands, cancel=%v input=%q cmds=%d", mock.wsGotCancel.Load(), app.composerText(), mock.commandCount())
	}

	// 6. [P0-2] System touch cancellation (FingerCancel / iOS touchesCancelled) while active in draft zone
	//    must CANCEL the recording instead of auto-sending half-spoken audio!
	mock.wsGotCancel.Store(false)
	partialCh = mock.armPartial()
	tt.FingerDown(ui.Point{X: cx, Y: cy})
	time.Sleep(160 * time.Millisecond)
	waitForPartial(t, partialCh, "system cancel")
	tt.Frame()

	tt.FingerMove(ui.Point{X: cx, Y: cy - 18}) // moved past 8pt touchSlop, still in draft zone
	tt.Frame()
	tt.FingerCancel()
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !mock.wsGotCancel.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !mock.wsGotCancel.Load() {
		t.Fatal("expected FingerCancel to send WS cancel frame")
	}
	time.Sleep(80 * time.Millisecond)
	if mock.commandCount() != 1 {
		t.Fatalf("FingerCancel must NEVER auto-send audio, got %d commands", mock.commandCount())
	}
	if activeCapStop.Load() < 4 {
		t.Fatalf("expected capture stop called for all 4 sessions, got %d", activeCapStop.Load())
	}
}

func TestMobileVoiceHoldBarAndMicToggleRealTouchPipeline(t *testing.T) {
	mock := newVoiceTestMockServer(t)
	_ = installSyntheticPCMFactory(t)
	app, tt := newVoiceTestHarness(t, mock.srv)

	// 1. Direct press-and-hold on right-edge mic button (mob-voice-toggle) works even when composer has text!
	app.setComposerText("已有草稿")
	tt.Frame()
	micRect, ok := tt.Find("按住说话")
	if !ok || micRect.W <= 0 {
		t.Fatalf("expected right-side mic button 按住说话, ok=%v rect=%+v", ok, micRect)
	}
	mx := micRect.X + micRect.W/2
	my := micRect.Y + micRect.H/2

	// Hold mic button -> slide up-left across screen midpoint (x=90 < 195) -> Cancel zone!
	mock.wsGotCancel.Store(false)
	partialCh := mock.armPartial()
	tt.FingerDown(ui.Point{X: mx, Y: my})
	time.Sleep(160 * time.Millisecond)
	waitForPartial(t, partialCh, "mic toggle cancel")
	tt.Frame()

	tt.FingerMove(ui.Point{X: mx - 20, Y: my - 25}) // > 8pt touchSlop
	tt.FingerMove(ui.Point{X: 90, Y: my - 85})      // screen left half -> cancel
	tt.Frame()
	if !tt.HasText("松手取消") {
		t.Fatalf("expected cancel zone from right-edge mic button when sliding to x=90, texts=%v", tt.Texts())
	}
	// Slide over to right half (x=310 > 195) -> Edit zone!
	tt.FingerMove(ui.Point{X: 310, Y: my - 85})
	tt.Frame()
	if !tt.HasText("松手编辑文字") {
		t.Fatalf("expected edit zone from right-edge mic button when sliding straight up to x=310, texts=%v", tt.Texts())
	}
	// Slide back to left half and release -> Cancel!
	tt.FingerMove(ui.Point{X: 90, Y: my - 85})
	tt.Frame()
	tt.FingerUp(ui.Point{X: 90, Y: my - 85})
	tt.Frame()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !mock.wsGotCancel.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !mock.wsGotCancel.Load() || mock.commandCount() != 0 {
		t.Fatalf("expected mic-button slide-left cancel with zero commands, cancel=%v cmds=%d", mock.wsGotCancel.Load(), mock.commandCount())
	}

	// 2. Quick tap mic button -> toggles full-width "按住说话" bar (mob-voice-hold-bar).
	app.setComposerText("")
	tt.Frame()
	tt.FingerDown(ui.Point{X: mx, Y: my})
	tt.FingerUp(ui.Point{X: mx, Y: my})
	tt.Frame()
	tt.Frame()
	if !app.voiceHolding {
		t.Fatal("expected quick tap on mic button to enter full-width voice hold bar mode")
	}

	barRect, ok := tt.Find("按住说话")
	if !ok || barRect.W < 100 {
		t.Fatalf("expected full-width 按住说话 bar, ok=%v rect=%+v", ok, barRect)
	}
	bx := barRect.X + barRect.W/2
	by := barRect.Y + barRect.H/2

	// Hold bar (immediate=true) -> slide up 85pt left -> Cancel (must NOT prematurely send past 8pt!).
	mock.wsGotCancel.Store(false)
	partialCh = mock.armPartial()
	tt.FingerDown(ui.Point{X: bx, Y: by})
	waitForPartial(t, partialCh, "bar cancel")
	tt.Frame()
	tt.FingerMove(ui.Point{X: bx, Y: by - 18})
	tt.Frame()
	if active, _, _, _, _ := app.voiceHoldSnapshot(); !active {
		t.Fatal("bar hold must stay active when sliding 18pt (> 8pt touchSlop)")
	}
	tt.FingerMove(ui.Point{X: 80, Y: by - 85})
	tt.Frame()
	if !tt.HasText("松手取消") {
		t.Fatalf("expected bar cancel zone 松手取消, texts=%v", tt.Texts())
	}
	tt.FingerUp(ui.Point{X: 80, Y: by - 85})
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !mock.wsGotCancel.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !mock.wsGotCancel.Load() || mock.commandCount() != 0 {
		t.Fatalf("expected bar slide-left cancel with zero commands, cancel=%v cmds=%d", mock.wsGotCancel.Load(), mock.commandCount())
	}

	// Hold bar -> slide up 85pt right -> Edit populates composerInput & exits voice bar mode!
	partialCh = mock.armPartial()
	tt.FingerDown(ui.Point{X: bx, Y: by})
	waitForPartial(t, partialCh, "bar edit")
	tt.Frame()
	tt.FingerMove(ui.Point{X: 300, Y: by - 85})
	tt.Frame()
	if !tt.HasText("松手编辑文字") {
		t.Fatalf("expected bar edit zone 松手编辑文字, texts=%v", tt.Texts())
	}
	tt.FingerUp(ui.Point{X: 300, Y: by - 85})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if app.composerText() == "帮我查一下今天的日志。" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if app.composerText() != "帮我查一下今天的日志。" || mock.commandCount() != 0 {
		t.Fatalf("expected bar edit to fill composer without sending, input=%q cmds=%d", app.composerText(), mock.commandCount())
	}
}

type countingRoundTripper struct {
	base  http.RoundTripper
	calls atomic.Int32
}

func (rt *countingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	return rt.base.RoundTrip(req)
}

func TestMobileVoiceHTTPFallbackContentTypeAndClient(t *testing.T) {
	var (
		gotPartMime atomic.Value
		gotAuth     atomic.Value
		gotOrigin   atomic.Value
		gotWavHead  atomic.Value
	)

	// Strict backend mirroring app-server-go/internal/audio/transcriptions.go MIME allowlist.
	allowed := map[string]bool{
		"audio/wav":   true,
		"audio/x-wav": true,
		"audio/webm":  true,
		"audio/ogg":   true,
		"audio/mp4":   true,
		"audio/mpeg":  true,
		"audio/aac":   true,
		"audio/flac":  true,
		"audio/x-m4a": true,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/ws-ticket":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "tk-fallback", "expires_in": 60})
		case "/api/v1/audio/local-stream":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			// Simulate local R2T2 plugin not running -> triggers HTTP fallback upon Stop().
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"error","message":"本地语音听写插件未运行（R2T2）"}`))
		case "/api/v1/audio/transcriptions":
			gotAuth.Store(r.Header.Get("Authorization"))
			gotOrigin.Store(r.Header.Get("Origin"))
			mr, err := r.MultipartReader()
			if err != nil {
				http.Error(w, `{"detail":"invalid multipart"}`, http.StatusBadRequest)
				return
			}
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					http.Error(w, `{"detail":"read part failed"}`, http.StatusBadRequest)
					return
				}
				if part.FormName() == "file" {
					rawMime := strings.ToLower(strings.TrimSpace(strings.Split(part.Header.Get("Content-Type"), ";")[0]))
					gotPartMime.Store(rawMime)
					if !allowed[rawMime] {
						w.WriteHeader(http.StatusUnsupportedMediaType)
						_, _ = w.Write([]byte(`{"detail":"不支持此音频格式。"}`))
						return
					}
					data, _ := io.ReadAll(part)
					if len(data) >= 12 {
						gotWavHead.Store(string(data[:4]) + "/" + string(data[8:12]))
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{"text": "云端兜底转写成功"})
					return
				}
			}
			http.Error(w, `{"detail":"missing file part"}`, http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_ = installSyntheticPCMFactory(t)

	// Inject a custom RoundTripper into api.Client to prove http.DefaultClient is NOT used!
	rt := &countingRoundTripper{base: srv.Client().Transport}
	customHTTP := &http.Client{Transport: rt}
	cl := api.NewClientWithHTTP(srv.URL, "secret-token-42", customHTTP)

	doneCh := make(chan string, 1)
	errCh := make(chan string, 1)
	ctrl, err := startMobileVoiceStream(cl, mobileVoiceStreamCallbacks{
		onDone: func(text string) {
			doneCh <- text
		},
		onError: func(msg string) {
			errCh <- msg
		},
	})
	if err != nil {
		t.Fatalf("startMobileVoiceStream: %v", err)
	}

	// Wait until synthetic PCM frames have buffered (>= 3200 bytes) and WS failure switched to HTTP fallback.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ctrl.mu.Lock()
		ready := ctrl.wsFailedForHTTP && ctrl.backupPCM.Len() >= 6400
		ctrl.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	beforeCalls := rt.calls.Load()
	ctrl.Stop()

	select {
	case text := <-doneCh:
		if text != "云端兜底转写成功" {
			t.Fatalf("unexpected fallback transcript: %q", text)
		}
	case errMsg := <-errCh:
		t.Fatalf("HTTP fallback transcription failed (expected 200, not 415): %s", errMsg)
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for HTTP transcription fallback result")
	}

	if mime, _ := gotPartMime.Load().(string); mime != "audio/wav" {
		t.Fatalf("expected multipart part Content-Type=audio/wav, got %q", mime)
	}
	if auth, _ := gotAuth.Load().(string); auth != "Bearer secret-token-42" {
		t.Fatalf("expected Authorization Bearer header, got %q", auth)
	}
	if origin, _ := gotOrigin.Load().(string); origin != srv.URL {
		t.Fatalf("expected Origin header %q from api.Client, got %q", srv.URL, origin)
	}
	if head, _ := gotWavHead.Load().(string); head != "RIFF/WAVE" {
		t.Fatalf("expected valid RIFF/WAVE payload, got %q", head)
	}
	if rt.calls.Load() <= beforeCalls {
		t.Fatalf("expected HTTP fallback to execute through api.Client's custom HTTP transport, calls before=%d after=%d", beforeCalls, rt.calls.Load())
	}

	// Verify WAV header encoder directly as well.
	wav := encodePCM16MonoWAV(bytes.Repeat([]byte{0x01, 0x02}, 1600), 16000)
	if len(wav) != 44+3200 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("unexpected WAV encoding: len=%d", len(wav))
	}
}
