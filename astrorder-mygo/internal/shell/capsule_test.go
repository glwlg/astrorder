package shell

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

const capsuleAuditSnapDir = "/home/luwei/.gemini/antigravity-cli/brain/6b9e791f-f62b-4efe-85fa-10e2f99a6685/snapshots"

type mockCapsuleRecServer struct {
	mu            sync.Mutex
	rec           api.NativeRecordingStatus
	startCalls    int
	pauseCalls    int
	resumeCalls   int
	bookmarkCalls int
	stopCalls     int
}

func newMockCapsuleRecServer(t *testing.T) (*mockCapsuleRecServer, *httptest.Server) {
	t.Helper()
	m := &mockCapsuleRecServer{
		rec: api.NativeRecordingStatus{State: "idle"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		writeJSON := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		switch r.URL.Path {
		case "/api/v1/meetings":
			if r.Method == http.MethodPost {
				var rec api.MeetingRecord
				_ = json.NewDecoder(r.Body).Decode(&rec)
				writeJSON(rec)
				return
			}
			writeJSON(map[string]any{"items": []api.MeetingRecord{
				{
					ID:              "mtg-cap-1",
					Title:           "产品路线图同步会",
					MeetingDate:     "2026-12-29",
					DurationSeconds: 920,
					Participants:    []string{"陆微", "王工"},
					Summary:         "讨论悬浮录音胶囊与实时声纹标注体验。",
					MinutesMarkdown: "## 会议纪要\n\n- 恢复原生悬浮录音胶囊自动弹出\n- 补齐双栏纪要页发言人改名与声纹入库\n",
					Segments: []api.MeetingTranscriptSegment{
						{ID: "cseg-1", Timestamp: "00:10", Seconds: 10, Speaker: "陆微", Track: "mic", Text: "今天重点验收悬浮录音胶囊的自动弹出和双轨状态展示。"},
						{ID: "cseg-2", Timestamp: "00:28", Seconds: 28, Speaker: "王工", ClusterID: "spk_1", ProfileID: "vp-2", Text: "远程音频伴侣连上后，胶囊也会同步展示远程麦克风标识。"},
					},
					ActionItems: []api.MeetingActionItem{},
				},
			}})
		case "/api/v1/meetings/action-items":
			writeJSON(map[string]any{"items": []api.MeetingActionItem{}, "open_count": 0})
		case "/api/v1/meetings/settings":
			writeJSON(api.MeetingSettings{ModelSource: "global", EffectiveModel: "deepseek-chat", OwnerName: "陆微", SummaryStyle: "concise"})
		case "/api/v1/audio/local-plugin":
			writeJSON(api.AudioPluginStatus{Name: "local-voice", Enabled: true, State: "ready", Model: "SenseVoiceSmall"})
		case "/api/v1/audio/voiceprint-plugin":
			writeJSON(api.AudioPluginStatus{Name: "voiceprint", Enabled: true, State: "ready", Model: "CAM++", ProfileCount: 2})
		case "/api/v1/audio/tts-plugin":
			writeJSON(api.AudioPluginStatus{Name: "local-tts", Enabled: false, State: "disabled"})
		case "/api/v1/audio/speaker-profiles":
			writeJSON(map[string]any{"items": []api.SpeakerProfile{
				{ID: "vp-1", Name: "陆微", SampleCount: 10, Dim: 192},
				{ID: "vp-2", Name: "王工", SampleCount: 6, Dim: 192},
			}})
		case "/api/v1/audio/companions":
			writeJSON(api.AudioCompanionsResponse{
				BinaryAvailable: true,
				Companions: []api.AudioCompanionInfo{
					{ID: "comp-1", Name: "公司笔记本", Platform: "windows/amd64", SystemAudioSupported: true, MicSupported: true},
				},
			})
		case "/api/v1/services/providers":
			writeJSON(api.AIProvidersConfig{EffectiveModel: "deepseek-chat"})
		case "/api/v1/network/config":
			writeJSON(api.NetworkConfig{LocalIP: "192.168.1.10", Port: 30001})
		case "/api/v1/noosphere/meeting-copilot":
			writeJSON(map[string]any{"ok": true, "items": []api.NoosphereMeetingWhisper{}})
		case "/api/v1/audio/native-recording/status":
			writeJSON(m.rec)
		case "/api/v1/audio/native-recording/start":
			m.startCalls++
			var req api.NativeRecordingStartRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mode := req.Mode
			if mode == "" {
				mode = "dual"
			}
			m.rec = api.NativeRecordingStatus{
				State:          "recording",
				SessionID:      "sess-cap-1",
				MeetingID:      req.MeetingID,
				Title:          req.Title,
				Mode:           mode,
				EffectiveMode:  mode,
				CompanionID:    req.CompanionID,
				ElapsedSeconds: 74,
				RMS:            0.68,
				LiveText:       "正在同步远程双轨采音与实时声纹识别…",
				LiveStartSec:   70,
				SegmentCount:   2,
			}
			writeJSON(m.rec)
		case "/api/v1/audio/native-recording/pause":
			m.pauseCalls++
			m.rec.State = "paused"
			writeJSON(m.rec)
		case "/api/v1/audio/native-recording/resume":
			m.resumeCalls++
			m.rec.State = "recording"
			writeJSON(m.rec)
		case "/api/v1/audio/native-recording/bookmark":
			m.bookmarkCalls++
			writeJSON(m.rec)
		case "/api/v1/audio/native-recording/stop":
			m.stopCalls++
			m.rec = api.NativeRecordingStatus{State: "idle", Completed: true}
			writeJSON(m.rec)
		default:
			writeJSON(map[string]any{"ok": true})
		}
	}))
	return m, srv
}

func waitShellCond(t *testing.T, tt *ui.Tester, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()
	if !cond() {
		t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
	}
}

func TestCapsuleAutoShowsWhenRecordingStartsFromMeetingsPage(t *testing.T) {
	ui.TakeTurn(t)
	mb, srv := newMockCapsuleRecServer(t)
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	wb := NewWorkbench(store, client, perf.NewCollector(32))
	defer wb.Stop()
	wb.Navigate(state.RouteMeetings, "")

	tt := ui.NewTester(wb.View, 1440, 900)
	t.Cleanup(tt.Close)

	waitShellCond(t, tt, 3*time.Second, "meetings page loaded", func() bool {
		return tt.HasText("开始录音") && tt.HasText("产品路线图同步会")
	})

	if wb.CapsuleVisible() {
		t.Fatalf("expected floating capsule to be hidden initially while idle")
	}

	// Select existing meeting so Dual-Pane studio is open behind the active floating recording capsule
	if err := tt.Click("产品路线图同步会"); err != nil {
		t.Fatalf("select meeting: %v", err)
	}
	tt.Frame()

	// 1. Click "开始新会议录制" inside the opened meeting dock -> MUST automatically show the floating recording capsule!
	if err := tt.Click("开始新会议录制"); err != nil {
		t.Fatalf("click 开始新会议录制: %v", err)
	}
	waitShellCond(t, tt, 3*time.Second, "capsule auto-shown with live recording telemetry", func() bool {
		return wb.CapsuleVisible() &&
			tt.HasText("REC") &&
			tt.HasText("01:14") &&
			tt.HasText("双轨") &&
			tt.HasText("悬浮胶囊")
	})

	// Capture full-window 1440x900 screenshot showing the Floating Recording Capsule active over Meetings!
	if err := os.MkdirAll(capsuleAuditSnapDir, 0o755); err == nil {
		tt.Frame()
		if img := tt.Image(); img != nil {
			if f, err := os.Create(filepath.Join(capsuleAuditSnapDir, "audit_floating_capsule_active.png")); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
	}

	// 2. Click Hide (—) on the capsule -> hides WITHOUT stopping recording, and background polls MUST respect userDismissed!
	if err := tt.Click("隐藏录音胶囊"); err != nil {
		t.Fatalf("click 隐藏录音胶囊: %v", err)
	}
	tt.Frame()
	if wb.CapsuleVisible() {
		t.Fatalf("expected capsule hidden after clicking Hide")
	}
	if !wb.MeetingsPage().IsRecordingActive() {
		t.Fatalf("hiding capsule must NOT stop active recording")
	}
	// Simulate another background status sync while dismissed -> must NOT pop back up rudely!
	wb.capsule.SyncRecordingStatus(api.NativeRecordingStatus{
		State:          "recording",
		Mode:           "dual",
		ElapsedSeconds: 78,
		RMS:            0.55,
	}, false)
	tt.Frame()
	if wb.CapsuleVisible() {
		t.Fatalf("background status poll should respect userDismissed while recording continues")
	}
	if !tt.HasText("显示胶囊") {
		t.Fatalf("expected Meetings toolbar to offer 显示胶囊 when hidden during active recording; texts=%v", tt.Texts())
	}

	// 3. Click "显示胶囊" in Meetings toolbar (right-aligned, clear of Dynamic Island!) -> restores the floating capsule!
	if err := tt.Click("显示胶囊"); err != nil {
		t.Fatalf("click 显示胶囊: %v", err)
	}
	tt.Frame()
	if !wb.CapsuleVisible() {
		t.Fatalf("expected capsule visible again after clicking 显示胶囊")
	}

	// 4. Switch away to Chat route -> Floating Recording Capsule MUST remain floating on top,
	// and Pause -> Resume -> Bookmark -> Stop directly on the capsule must control recording cleanly!
	wb.Navigate(state.RouteChat, "")
	tt.Frame()
	if !wb.CapsuleVisible() {
		t.Fatalf("expected floating capsule to stay visible when navigating to Chat")
	}

	if err := tt.Click("暂停录音"); err != nil {
		t.Fatalf("click 暂停录音 on capsule: %v", err)
	}
	waitShellCond(t, tt, 3*time.Second, "recording paused via capsule", func() bool {
		mb.mu.Lock()
		pc := mb.pauseCalls
		mb.mu.Unlock()
		return pc >= 1 && tt.HasText("PAUSED")
	})

	if err := tt.Click("继续录音"); err != nil {
		t.Fatalf("click 继续录音 on capsule: %v", err)
	}
	waitShellCond(t, tt, 3*time.Second, "recording resumed via capsule", func() bool {
		mb.mu.Lock()
		rc := mb.resumeCalls
		mb.mu.Unlock()
		return rc >= 1 && tt.HasText("REC")
	})

	if err := tt.Click("标记重点"); err != nil {
		t.Fatalf("click 标记重点 on capsule: %v", err)
	}
	waitShellCond(t, tt, 3*time.Second, "bookmark triggered via capsule", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.bookmarkCalls >= 1
	})

	if err := tt.Click("停止录音"); err != nil {
		t.Fatalf("click 停止录音 on capsule: %v", err)
	}
	waitShellCond(t, tt, 3*time.Second, "recording stopped and capsule auto-hidden", func() bool {
		mb.mu.Lock()
		sc := mb.stopCalls
		mb.mu.Unlock()
		return sc >= 1 && !wb.CapsuleVisible() && !wb.MeetingsPage().IsRecordingActive()
	})
	assertCleanShellReactivity(t, tt)
}

func TestCapsuleStandaloneWindowAndRemoteCompanionBadge(t *testing.T) {
	ui.TakeTurn(t)
	store := state.NewStore()
	wb := NewWorkbench(store, nil, perf.NewCollector(32))
	defer wb.Stop()

	// Verify Toggle shows & hides cleanly in standby mode
	if wb.CapsuleVisible() {
		t.Fatalf("capsule should start hidden")
	}
	wb.ToggleRecordingCapsule()
	if !wb.CapsuleVisible() {
		t.Fatalf("ToggleRecordingCapsule should show capsule")
	}
	wb.ToggleRecordingCapsule()
	if wb.CapsuleVisible() {
		t.Fatalf("second ToggleRecordingCapsule should hide capsule")
	}

	// Simulate real-time SSE recording event with Remote Audio Companion active
	evPayload, _ := json.Marshal(api.NativeRecordingStatus{
		State:          "recording",
		SessionID:      "sse-rec-1",
		Mode:           "dual",
		EffectiveMode:  "dual",
		CompanionID:    "comp-laptop-1",
		CompanionName:  "公司笔记本",
		ElapsedSeconds: 125,
		RMS:            0.74,
		LiveText:       "正在通过公司笔记本采集线上评审会议…",
	})
	wb.capsule.HandleRecordingEvent(api.EventEnvelope{
		Type: "audio.native_recording.state",
		Data: evPayload,
	})
	if !wb.CapsuleVisible() {
		t.Fatalf("expected SSE audio.native_recording.state(recording) to auto-show floating capsule")
	}

	// Render standalone native capsule window at exact capsuleWindowWidth x capsuleWindowHeight
	tt := ui.NewTester(wb.capsule.ViewWindow, capsuleWindowWidth, capsuleWindowHeight)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	for _, want := range []string{"REC", "02:05", "远程·公司笔记本"} {
		if !tt.HasText(want) {
			t.Fatalf("expected standalone capsule window to render %q; texts=%v", want, tt.Texts())
		}
	}

	// Verify rendered capsule image is non-empty and buttons sit cleanly inside pill bounds without clipping
	img := tt.Image()
	if img == nil || img.Bounds().Dx() != capsuleWindowWidth || img.Bounds().Dy() != capsuleWindowHeight {
		t.Fatalf("unexpected capsule window image bounds: %v", img)
	}
	pillRect, ok := tt.Find("星序录音悬浮胶囊")
	if !ok {
		t.Fatalf("expected to find capsule pill region")
	}
	for _, label := range []string{"暂停录音", "标记重点", "停止录音", "打开会议工作台", "隐藏录音胶囊"} {
		btnRect, found := tt.Find(label)
		if !found {
			t.Fatalf("missing capsule control %q", label)
		}
		if btnRect.X < pillRect.X || btnRect.X+btnRect.W > pillRect.X+pillRect.W+0.5 ||
			btnRect.Y < pillRect.Y || btnRect.Y+btnRect.H > pillRect.Y+pillRect.H+0.5 {
			t.Fatalf("capsule button %q rect %+v clips outside pill %+v", label, btnRect, pillRect)
		}
	}

	// Save standalone native capsule window preview PNG
	if err := os.MkdirAll(capsuleAuditSnapDir, 0o755); err == nil {
		if f, err := os.Create(filepath.Join(capsuleAuditSnapDir, "audit_floating_capsule_window.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}

	// Verify openMeetings control navigates back to RouteMeetings
	wb.Navigate(state.RouteChat, "")
	if err := tt.Click("打开会议工作台"); err != nil {
		t.Fatalf("click 打开会议工作台: %v", err)
	}
	tt.Frame()
	if rt, _ := store.CurrentRoute(); rt != state.RouteMeetings {
		t.Fatalf("expected OpenMeetings to navigate to RouteMeetings, got %q", rt)
	}
	assertCleanShellReactivity(t, tt)
}

func TestCapsuleDesktopPositioningAndClamping(t *testing.T) {
	area := mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}
	x, y := defaultCapsulePosition(capsuleWindowWidth, capsuleWindowHeight, area)
	if wantX := (1920 - capsuleWindowWidth) / 2; x != wantX {
		t.Fatalf("defaultCapsulePosition X = %d, want %d", x, wantX)
	}
	if wantY := 1040 - capsuleWindowHeight - 24; y != wantY {
		t.Fatalf("defaultCapsulePosition Y = %d, want %d", y, wantY)
	}

	// On-screen position stays untouched (preserves user drag!)
	cx, cy, changed := clampCapsulePosition(1200, 120, capsuleWindowWidth, capsuleWindowHeight, area, 12)
	if changed || cx != 1200 || cy != 120 {
		t.Fatalf("expected on-screen position preserved, got (%d,%d) changed=%v", cx, cy, changed)
	}

	// Off-screen position (e.g. disconnected second monitor) clamps safely inside workArea
	cx, cy, changed = clampCapsulePosition(2800, 1500, capsuleWindowWidth, capsuleWindowHeight, area, 12)
	if !changed || cx > area.Width-capsuleWindowWidth-12 || cy > area.Height-capsuleWindowHeight-12 {
		t.Fatalf("expected off-screen position clamped inside workArea, got (%d,%d) changed=%v", cx, cy, changed)
	}

	// Empty workArea falls back cleanly
	fx, fy := defaultCapsulePosition(capsuleWindowWidth, capsuleWindowHeight, mygo.Rectangle{})
	if fx <= 0 || fy <= 0 {
		t.Fatalf("expected positive fallback coordinates, got (%d,%d)", fx, fy)
	}

	// Track badge formatting
	if lbl, remote := capsuleTrackBadge(api.NativeRecordingStatus{Mode: "dual"}); lbl != "双轨" || remote {
		t.Fatalf("unexpected dual badge: %q remote=%v", lbl, remote)
	}
	if lbl, remote := capsuleTrackBadge(api.NativeRecordingStatus{Mode: "system"}); lbl != "系统声" || remote {
		t.Fatalf("unexpected system badge: %q remote=%v", lbl, remote)
	}
	if lbl, remote := capsuleTrackBadge(api.NativeRecordingStatus{Mode: "mic"}); lbl != "麦克风" || remote {
		t.Fatalf("unexpected mic badge: %q remote=%v", lbl, remote)
	}
	if lbl, remote := capsuleTrackBadge(api.NativeRecordingStatus{CompanionName: "会议室笔记本"}); !strings.Contains(lbl, "会议室笔记本") || !remote {
		t.Fatalf("unexpected companion badge: %q remote=%v", lbl, remote)
	}
}
