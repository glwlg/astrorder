package meetings

import (
	"bytes"
	"encoding/json"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// synthTestWAV generates a valid 2-second 16kHz mono PCM WAV containing a 440Hz sine tone.
func synthTestWAV(t *testing.T) []byte {
	t.Helper()
	const sr = 16000
	const secs = 2
	samples := make([]float32, sr*secs)
	for i := range samples {
		env := float64(1)
		if i < 400 {
			env = float64(i) / 400
		}
		samples[i] = float32(0.55 * env * math.Sin(2*math.Pi*440*float64(i)/sr))
	}
	snd := audio.NewSound(sr, 1, samples)
	var buf bytes.Buffer
	if err := snd.WriteWAV(&buf); err != nil {
		t.Fatalf("WriteWAV: %v", err)
	}
	return buf.Bytes()
}

type mockMeetingsBackend struct {
	mu sync.Mutex

	wavBytes []byte

	meetings   []api.MeetingRecord
	recording  api.NativeRecordingStatus
	companions api.AudioCompanionsResponse
	networkCfg api.NetworkConfig
	settings   api.MeetingSettings
	localVoice api.AudioPluginStatus
	voiceprint api.AudioPluginStatus
	localTTS    api.AudioPluginStatus
	profiles    []api.SpeakerProfile
	providers   []api.AIProviderPublic
	whispers    []api.NoosphereMeetingWhisper

	startCalls         int
	pauseCalls         int
	resumeCalls        int
	bookmarkCalls      int
	stopCalls          int
	saveCalls          int
	deleteCalls        int
	summarizeCalls     int
	triageCalls        int
	patchActCalls      int
	delActCalls        int
	testSetCalls       int
	saveSetCalls       int
	pluginPutCalls     map[string]int
	renameProfCalls    int
	deleteProfCalls    int
	enrollSessionCalls int
	enrollAudioCalls   int
	transcribeMtgCalls int
	transcribeRawCalls int
	uploadAttCalls     int
	fetchModelsCalls   int
	captureMemCalls    int
	lastTrackInInbox   *bool
	failDiarizedTransc bool
}

func newMockMeetingsBackend(t *testing.T) (*mockMeetingsBackend, *httptest.Server) {
	t.Helper()
	doneTrue := true
	doneFalse := false
	nowRFC := time.Now().UTC().Format(time.RFC3339)

	mb := &mockMeetingsBackend{
		wavBytes:       synthTestWAV(t),
		pluginPutCalls: make(map[string]int),
		meetings: []api.MeetingRecord{
			{
				ID:              "mtg-1",
				Title:           "Q4 架构评审与音频路线图",
				MeetingDate:     "2026-12-28",
				DurationSeconds: 1850,
				Participants:    []string{"陆微", "王工", "陈敏"},
				Summary:         "确定 MyGo 原生音频波形播放器与远程音频伴侣方案，预计本周合入主干。",
				MinutesMarkdown: "## 会议结论\n\n- 采用 **MyGo `audio`** 流式解码与 **WSOLA 原声变速**\n- 支持远程音频伴侣跨机 WASAPI 双轨采音\n",
				Topics: []api.MeetingTopic{
					{Timestamp: "00:12", Title: "音频播放器架构", Detail: "采用 ReadPeaks 离线程峰值分析与可点击波形条"},
					{Timestamp: "00:45", Title: "远程伴侣体验", Detail: "在空白新会议页直接暴露远程音频伴侣入口"},
				},
				Decisions: []string{"默认启用 SetPreservesPitch(true) 保持原声人声"},
				Risks:     []string{"需兼容浏览器 WASM 与无音频设备环境"},
				Segments: []api.MeetingTranscriptSegment{
					{ID: "seg-1", Timestamp: "00:12", Seconds: 12, Speaker: "陆微", Track: "mic", Text: "我们先评审音频波形播放器的交互和原声变速实现。"},
					{ID: "seg-2", Timestamp: "00:45", Seconds: 45, Speaker: "王工", ClusterID: "spk_1", ProfileID: "sp-2", Text: "WSOLA 开启后 1.5x 和 2.0x 人声都很自然，内存占用也很低。", Bookmarked: true},
				},
				ActionItems: []api.MeetingActionItem{
					{ID: "act-1", MeetingID: "mtg-1", MeetingTitle: "Q4 架构评审与音频路线图", Text: "完成音频波形播放器单元测试", Owner: "陆微", DueDate: "2026-12-30", Priority: "high", Status: "open"},
					{ID: "act-2", MeetingID: "mtg-1", MeetingTitle: "Q4 架构评审与音频路线图", Text: "补充远程伴侣配对说明文档", Owner: "陈敏", DueDate: "2026-12-31", Priority: "medium", Status: "done"},
				},
				Attachments: []api.MeetingAttachment{
					{ID: "att-wav", Name: "review-session.wav", MediaType: "audio/wav", URL: "/api/v1/attachments/audio/sample.wav", SizeBytes: 64044},
				},
				Model:     "deepseek-chat",
				Completed: &doneTrue,
			},
			{
				ID:              "mtg-2",
				Title:           "客户需求访谈（待整理）",
				MeetingDate:     "2026-12-27",
				DurationSeconds: 620,
				Participants:    []string{"陆微", "李总"},
				Transcript:      "[00:05] 李总：希望会议记录可以一键导出 Markdown。",
				ActionItems:     []api.MeetingActionItem{},
				Attachments: []api.MeetingAttachment{
					{ID: "att-mp3", Name: "interview.mp3", MediaType: "audio/mpeg", URL: "/api/v1/attachments/audio/unsupported.mp3", SizeBytes: 1024},
				},
				Completed: &doneFalse,
			},
		},
		recording: api.NativeRecordingStatus{
			State: "idle",
		},
		companions: api.AudioCompanionsResponse{
			BinaryAvailable: true,
			Companions: []api.AudioCompanionInfo{
				{
					ID:                   "comp-laptop-1",
					Name:                 "公司笔记本-Win11",
					Hostname:             "CORP-THINKPAD",
					Platform:             "windows/amd64",
					Version:              "0.9.4",
					SystemAudioSupported: true,
					MicSupported:         true,
					ConnectedAt:          nowRFC,
					LastSeenAt:           nowRFC,
					Capturing:            false,
				},
			},
		},
		networkCfg: api.NetworkConfig{
			PublicURL: "https://astrorder.corp.example",
			LocalIP:   "192.168.1.25",
			Port:      30001,
			Token:     "pair-secret-token",
		},
		settings: api.MeetingSettings{
			ModelSource:              "global",
			Model:                    "deepseek-chat",
			EffectiveModel:           "deepseek-chat",
			GlobalModel:              "deepseek-chat",
			OwnerName:                "陆微",
			SummaryStyle:             "concise",
			AutoSummarize:            true,
			AutoSummarizeIntervalSec: 30,
		},
		localVoice: api.AudioPluginStatus{
			Name:                 "local-voice",
			Enabled:              true,
			State:                "ready",
			Available:            true,
			Model:                "SenseVoiceSmall",
			SystemAudioSupported: true,
		},
		voiceprint: api.AudioPluginStatus{
			Name:         "voiceprint",
			Enabled:      true,
			State:        "ready",
			Available:    true,
			Model:        "3D-Speaker-CAM++",
			ProfileCount: 2,
		},
		localTTS: api.AudioPluginStatus{
			Name:      "local-tts",
			Enabled:   false,
			State:     "disabled",
			Available: true,
			Model:     "Kokoro-82M",
		},
		profiles: []api.SpeakerProfile{
			{ID: "sp-1", Name: "陆微", SampleCount: 14, Dim: 192, UpdatedAt: "2026-12-28"},
			{ID: "sp-2", Name: "王工", SampleCount: 8, Dim: 192, UpdatedAt: "2026-12-27"},
		},
		providers: []api.AIProviderPublic{
			{
				ID:        "prv_magpie",
				Name:      "公司 Magpie 网关",
				Protocol:  "openai",
				Vendor:    "magpie",
				BaseURL:   "https://magpie.example.com/v1",
				APIKeySet: true,
				Models:    []string{"deepseek-chat", "qwen-plus"},
				Enabled:   true,
			},
			{
				ID:        "prv_gemini",
				Name:      "Google Gemini",
				Protocol:  "gemini",
				BaseURL:   "https://generativelanguage.googleapis.com/v1beta",
				APIKeySet: true,
				Models:    []string{"gemini-2.5-flash"},
				Enabled:   true,
			},
		},
		whispers: []api.NoosphereMeetingWhisper{
			{
				ID:                 "wh-1",
				MeetingID:          "mtg-1",
				RealmID:            "realm_work",
				Seconds:            45,
				Speaker:            "王工",
				Kind:               "commitment_detected",
				Severity:           "high",
				Headline:           "检测到承诺：本周五前合入主干",
				Detail:             "王工提及 WSOLA 变速与波形测试将于本周五前完成合入。",
				DetectedCommitment: "本周五前合入音频波形播放器主干",
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mb.mu.Lock()
		defer mb.mu.Unlock()

		writeJSON := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}

		switch r.URL.Path {
		case "/api/v1/meetings":
			switch r.Method {
			case http.MethodGet:
				writeJSON(map[string]any{"items": mb.meetings})
			case http.MethodPost:
				mb.saveCalls++
				var rec api.MeetingRecord
				_ = json.NewDecoder(r.Body).Decode(&rec)
				if rec.ID == "" {
					rec.ID = "mtg-new"
				}
				found := false
				for i := range mb.meetings {
					if mb.meetings[i].ID == rec.ID {
						mb.meetings[i] = rec
						found = true
						break
					}
				}
				if !found {
					mb.meetings = append([]api.MeetingRecord{rec}, mb.meetings...)
				}
				writeJSON(rec)
			case http.MethodDelete:
				mb.deleteCalls++
				id := r.URL.Query().Get("id")
				next := make([]api.MeetingRecord, 0, len(mb.meetings))
				for _, m := range mb.meetings {
					if m.ID != id {
						next = append(next, m)
					}
				}
				mb.meetings = next
				writeJSON(map[string]any{"ok": true})
			}

		case "/api/v1/meetings/summarize":
			mb.summarizeCalls++
			var req api.MeetingSummarizeRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			writeJSON(api.MeetingSummarizeResponse{
				OK:              true,
				Mode:            "llm",
				LLMConfigured:   true,
				Model:           "deepseek-chat",
				Title:           req.Title,
				Summary:         "AI 提炼完成：波形播放器和远程伴侣已对齐验收标准。",
				Decisions:       []string{"采用原生 MyGo 波形播放器"},
				Risks:           []string{"持续监控多格式解码兜底"},
				MinutesMarkdown: "## AI 最新纪要\n\n- 波形播放与声纹分离全部验证通过。\n",
			})

		case "/api/v1/meetings/triage":
			mb.triageCalls++
			writeJSON(map[string]any{
				"should_update":  true,
				"recommendation": "建议将波形测试与伴侣文档纳入本周里程碑追踪",
			})

		case "/api/v1/meetings/action-items":
			switch r.Method {
			case http.MethodGet:
				var all []api.MeetingActionItem
				openCnt := 0
				for _, m := range mb.meetings {
					for _, it := range m.ActionItems {
						if it.Status != "done" {
							openCnt++
						}
						all = append(all, it)
					}
				}
				writeJSON(map[string]any{"items": all, "open_count": openCnt})
			case http.MethodPatch:
				mb.patchActCalls++
				var req api.MeetingActionItemPatchRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				var updated api.MeetingActionItem
				for i := range mb.meetings {
					for j := range mb.meetings[i].ActionItems {
						if mb.meetings[i].ActionItems[j].ID == req.ItemID {
							it := &mb.meetings[i].ActionItems[j]
							if req.Status != nil {
								it.Status = *req.Status
							}
							if req.Text != nil {
								it.Text = *req.Text
							}
							if req.Owner != nil {
								it.Owner = *req.Owner
							}
							if req.DueDate != nil {
								it.DueDate = *req.DueDate
							}
							if req.Priority != nil {
								it.Priority = *req.Priority
							}
							if req.TrackInInbox != nil {
								v := *req.TrackInInbox
								it.TrackInInbox = &v
								mb.lastTrackInInbox = &v
							}
							if req.Ownership != nil {
								it.Ownership = *req.Ownership
							}
							updated = *it
						}
					}
				}
				writeJSON(updated)
			case http.MethodDelete:
				mb.delActCalls++
				itemID := r.URL.Query().Get("item_id")
				for i := range mb.meetings {
					next := make([]api.MeetingActionItem, 0, len(mb.meetings[i].ActionItems))
					for _, it := range mb.meetings[i].ActionItems {
						if it.ID != itemID {
							next = append(next, it)
						}
					}
					mb.meetings[i].ActionItems = next
				}
				writeJSON(map[string]any{"ok": true})
			}

		case "/api/v1/meetings/settings":
			switch r.Method {
			case http.MethodGet:
				writeJSON(mb.settings)
			case http.MethodPut:
				mb.saveSetCalls++
				var s api.MeetingSettings
				_ = json.NewDecoder(r.Body).Decode(&s)
				if s.EffectiveModel == "" {
					s.EffectiveModel = s.Model
				}
				mb.settings = s
				writeJSON(mb.settings)
			}

		case "/api/v1/meetings/settings/test":
			mb.testSetCalls++
			writeJSON(api.MeetingSettingsTestResponse{
				OK:        true,
				Model:     "deepseek-chat",
				LatencyMs: 42,
			})

		case "/api/v1/audio/native-recording/status":
			writeJSON(mb.recording)

		case "/api/v1/audio/native-recording/start":
			mb.startCalls++
			var req api.NativeRecordingStartRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			compName := ""
			if req.CompanionID == "comp-laptop-1" {
				compName = "公司笔记本-Win11"
			}
			mb.recording = api.NativeRecordingStatus{
				State:          "recording",
				SessionID:      "rec-sess-1",
				MeetingID:      req.MeetingID,
				Title:          req.Title,
				Mode:           req.Mode,
				EffectiveMode:  req.Mode,
				CompanionID:    req.CompanionID,
				CompanionName:  compName,
				ElapsedSeconds: 65,
				RMS:            0.62,
				LiveText:       "正在测试原生录音实时转写流…",
				LiveStartSec:   62,
				SegmentCount:   1,
				Segments: []api.NativeRecordingSegment{
					{ID: "live-1", StartSec: 3, EndSec: 8, Speaker: "陆微", Text: "原生录音已成功启动。"},
				},
			}
			writeJSON(mb.recording)

		case "/api/v1/audio/native-recording/pause":
			mb.pauseCalls++
			mb.recording.State = "paused"
			writeJSON(mb.recording)

		case "/api/v1/audio/native-recording/resume":
			mb.resumeCalls++
			mb.recording.State = "recording"
			writeJSON(mb.recording)

		case "/api/v1/audio/native-recording/bookmark":
			mb.bookmarkCalls++
			if len(mb.recording.Segments) > 0 {
				mb.recording.Segments[len(mb.recording.Segments)-1].Bookmarked = true
			}
			writeJSON(mb.recording)

		case "/api/v1/audio/native-recording/stop":
			mb.stopCalls++
			mb.recording = api.NativeRecordingStatus{State: "idle", Completed: true}
			writeJSON(mb.recording)

		case "/api/v1/audio/companions":
			writeJSON(mb.companions)

		case "/api/v1/network/config":
			writeJSON(mb.networkCfg)

		case "/api/v1/audio/local-plugin":
			if r.Method == http.MethodPut {
				mb.pluginPutCalls["local-voice"]++
				var body struct{ Enabled bool `json:"enabled"` }
				_ = json.NewDecoder(r.Body).Decode(&body)
				mb.localVoice.Enabled = body.Enabled
				if body.Enabled {
					mb.localVoice.State = "ready"
				} else {
					mb.localVoice.State = "disabled"
				}
			}
			writeJSON(mb.localVoice)

		case "/api/v1/audio/voiceprint-plugin":
			if r.Method == http.MethodPut {
				mb.pluginPutCalls["voiceprint"]++
				var body struct{ Enabled bool `json:"enabled"` }
				_ = json.NewDecoder(r.Body).Decode(&body)
				mb.voiceprint.Enabled = body.Enabled
				if body.Enabled {
					mb.voiceprint.State = "ready"
				} else {
					mb.voiceprint.State = "disabled"
				}
			}
			writeJSON(mb.voiceprint)

		case "/api/v1/audio/tts-plugin":
			if r.Method == http.MethodPut {
				mb.pluginPutCalls["local-tts"]++
				var body struct{ Enabled bool `json:"enabled"` }
				_ = json.NewDecoder(r.Body).Decode(&body)
				mb.localTTS.Enabled = body.Enabled
				if body.Enabled {
					mb.localTTS.State = "ready"
				} else {
					mb.localTTS.State = "disabled"
				}
			}
			writeJSON(mb.localTTS)

		case "/api/v1/audio/speaker-profiles":
			switch r.Method {
			case http.MethodGet:
				writeJSON(map[string]any{"items": mb.profiles})
			case http.MethodPost:
				ct := strings.ToLower(r.Header.Get("Content-Type"))
				if strings.Contains(ct, "multipart/form-data") {
					mb.enrollAudioCalls++
					_ = r.ParseMultipartForm(8 << 20)
					name := strings.TrimSpace(r.FormValue("name"))
					if name == "" {
						name = "新说话人"
					}
					prof := api.SpeakerProfile{ID: "sp-audio-new", Name: name, SampleCount: 1, Dim: 192, UpdatedAt: "2026-12-29"}
					mb.profiles = append(mb.profiles, prof)
					writeJSON(prof)
				} else {
					mb.enrollSessionCalls++
					var req api.SpeakerEnrollSessionRequest
					_ = json.NewDecoder(r.Body).Decode(&req)
					prof := api.SpeakerProfile{ID: "sp-sess-new", Name: req.Name, SampleCount: 3, Dim: 192, UpdatedAt: "2026-12-29"}
					mb.profiles = append(mb.profiles, prof)
					writeJSON(prof)
				}
			case http.MethodPatch:
				mb.renameProfCalls++
				var body struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				var updated api.SpeakerProfile
				for i := range mb.profiles {
					if mb.profiles[i].ID == body.ID {
						mb.profiles[i].Name = body.Name
						updated = mb.profiles[i]
						break
					}
				}
				writeJSON(updated)
			case http.MethodDelete:
				mb.deleteProfCalls++
				id := r.URL.Query().Get("id")
				next := make([]api.SpeakerProfile, 0, len(mb.profiles))
				for _, prof := range mb.profiles {
					if prof.ID != id {
						next = append(next, prof)
					}
				}
				mb.profiles = next
				writeJSON(map[string]any{"ok": true})
			}

		case "/api/v1/audio/transcribe-meeting":
			mb.transcribeMtgCalls++
			if mb.failDiarizedTransc {
				http.Error(w, `{"detail":"diarizer unavailable"}`, http.StatusServiceUnavailable)
				return
			}
			writeJSON(api.MeetingTranscribeResponse{
				SessionID:       "diar-sess-42",
				Text:            "[00:05] 说话人 1：导入音频转写测试成功。",
				DurationSeconds: 18,
				VadEngine:       "silero",
				VoiceprintReady: true,
				Segments: []api.MeetingTranscriptSegment{
					{ID: "imp-seg-1", Timestamp: "00:05", Seconds: 5, Speaker: "说话人 1", ClusterID: "spk_imp_1", Text: "导入音频转写测试成功。"},
				},
			})

		case "/api/v1/audio/transcriptions":
			mb.transcribeRawCalls++
			writeJSON(map[string]any{"text": "[00:02] 兜底单次转写内容已识别。"})

		case "/api/v1/services/providers":
			writeJSON(api.AIProvidersConfig{
				Providers:             mb.providers,
				DefaultProviderID:     "prv_magpie",
				DefaultModel:          "deepseek-chat",
				EffectiveConfigured:   true,
				EffectiveModel:        "deepseek-chat",
				EffectiveProviderName: "公司 Magpie 网关",
			})

		case "/api/v1/services/providers/models":
			mb.fetchModelsCalls++
			writeJSON(map[string]any{"models": []string{"gemini-2.5-flash", "gemini-2.5-pro"}, "count": 2})

		case "/api/v1/attachments":
			mb.uploadAttCalls++
			writeJSON(api.Attachment{
				ID:        "att-up-1",
				Name:      "architecture-board.png",
				MediaType: "image/png",
				URL:       "/api/v1/attachments/img/architecture-board.png",
			})

		case "/api/v1/noosphere/meeting-copilot":
			writeJSON(map[string]any{"ok": true, "items": mb.whispers, "whispers": mb.whispers})

		case "/api/v1/noosphere/capture":
			mb.captureMemCalls++
			writeJSON(map[string]any{
				"ok":     true,
				"memory": api.NoosphereMemory{ID: "mem-1", RealmID: "realm_work", Kind: "commitment", Content: "本周五前合入音频波形播放器主干"},
			})

		case "/api/v1/attachments/audio/sample.wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(mb.wavBytes)

		case "/api/v1/attachments/audio/unsupported.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3\x03\x00\x00\x00\x00\x00\x00\xff\xfb\x90\x00fake-mp3-frame"))

		default:
			http.NotFound(w, r)
		}
	}))
	return mb, srv
}

func waitUntil(t *testing.T, tt *ui.Tester, timeout time.Duration, desc string, cond func() bool) {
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

func TestBlankNewPageAndAudioCompanionModal(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			_, srv := newMockMeetingsBackend(t)
			defer srv.Close()

			store := state.NewStore()
			store.SetDark(dark)
			client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
			page := NewPage(store, client)
			defer page.Close()

			var openedExternal string
			page.openExternalFn = func(u string, _ ui.Services) error {
				openedExternal = u
				return nil
			}

			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(theme.UITheme(dark))
				page.View(c)
			}, 1280, 820)

			// Wait for initial async fetch of meetings & companions
			waitUntil(t, tt, 3*time.Second, "meetings and companions loaded", func() bool {
				return tt.HasText("Q4 架构评审与音频路线图") && tt.HasText("远程音频伴侣")
			})

			// Blank new page MUST visibly display 远程音频伴侣 & quick recording controls!
			for _, mustHave := range []string{"远程音频伴侣", "开始录音", "开始实时录制", "全部", "录音中", "待整理", "已完成"} {
				if !tt.HasText(mustHave) {
					t.Fatalf("[%s] expected blank new page to show %q; texts=%v", mode, mustHave, tt.Texts())
				}
			}

			// Open Audio Companion modal via visible blank-page button
			if err := tt.Click("打开远程音频伴侣"); err != nil {
				t.Fatalf("[%s] click 打开远程音频伴侣: %v", mode, err)
			}
			waitUntil(t, tt, 2*time.Second, "companion modal contents", func() bool {
				return tt.HasText("远程音频伴侣（RDP 跨机采音）") && tt.HasText("公司笔记本-Win11")
			})

			// Select remote companion as recording source
			if err := tt.Click("设为录音源"); err != nil {
				t.Fatalf("[%s] click 设为录音源: %v", mode, err)
			}
			tt.Frame()
			if page.selectedCompanionID != "comp-laptop-1" {
				t.Fatalf("[%s] expected selectedCompanionID == comp-laptop-1, got %q", mode, page.selectedCompanionID)
			}
			if !tt.HasText("当前录音源") {
				t.Fatalf("[%s] expected 当前录音源 after picking companion", mode)
			}

			// Test 1-click download link opens CompanionDownloadURL via mygo.Shell.OpenExternal hook
			if err := tt.Click("下载伴侣程序"); err != nil {
				t.Fatalf("[%s] click 下载伴侣程序: %v", mode, err)
			}
			if openedExternal != client.CompanionDownloadURL() {
				t.Fatalf("[%s] expected download URL %q, got %q", mode, client.CompanionDownloadURL(), openedExternal)
			}

			// Test 1-click pairing code copy
			if err := tt.Click("复制配对口令"); err != nil {
				t.Fatalf("[%s] click 复制配对口令: %v", mode, err)
			}

			// Switch back to local device
			if err := tt.Click("使用本机设备"); err != nil {
				t.Fatalf("[%s] click 使用本机设备: %v", mode, err)
			}
			tt.Frame()
			if page.selectedCompanionID != "local" {
				t.Fatalf("[%s] expected selectedCompanionID == local, got %q", mode, page.selectedCompanionID)
			}

			// Close modal
			if err := tt.Click("关闭伴侣面板"); err != nil {
				t.Fatalf("[%s] click 关闭伴侣面板: %v", mode, err)
			}
			tt.Frame()
			if page.companionModalOpen {
				t.Fatalf("[%s] expected companion modal closed", mode)
			}
		})
	}
}

func TestLiveRecordingControlsAndQuickRecord(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			mb, srv := newMockMeetingsBackend(t)
			defer srv.Close()

			store := state.NewStore()
			store.SetDark(dark)
			client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
			page := NewPage(store, client)
			defer page.Close()

			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(theme.UITheme(dark))
				page.View(c)
			}, 1280, 820)

			waitUntil(t, tt, 3*time.Second, "initial load", func() bool {
				return tt.HasText("开始录音")
			})

			// Start recording via Braun orange 开始录音 button
			if err := tt.Click("开始录音"); err != nil {
				t.Fatalf("[%s] click 开始录音: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "recording active telemetry", func() bool {
				return tt.HasText("REC") && tt.HasText("01:05") && tt.HasText("暂停录音") && tt.HasText("标记重点") && tt.HasText("结束录音")
			})
			if !tt.HasText("正在测试原生录音实时转写流…") {
				t.Fatalf("[%s] expected live transcript tail while recording; texts=%v", mode, tt.Texts())
			}

			// Pause recording
			if err := tt.Click("暂停录音"); err != nil {
				t.Fatalf("[%s] click 暂停录音: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "recording paused", func() bool {
				return tt.HasText("PAUSED") && tt.HasText("继续录音")
			})

			// Resume via TriggerQuickRecord (Ctrl+Alt+R resumes when paused!)
			page.TriggerQuickRecord()
			waitUntil(t, tt, 3*time.Second, "recording resumed via TriggerQuickRecord", func() bool {
				return tt.HasText("REC") && tt.HasText("暂停录音")
			})

			// Bookmark live segment
			if err := tt.Click("标记重点"); err != nil {
				t.Fatalf("[%s] click 标记重点: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "bookmark endpoint hit", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.bookmarkCalls == 1
			})

			// Stop via TriggerQuickRecord (Ctrl+Alt+R stops when recording!)
			page.TriggerQuickRecord()
			waitUntil(t, tt, 3*time.Second, "recording stopped via TriggerQuickRecord", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.stopCalls == 1 && tt.HasText("开始录音")
			})
		})
	}
}

func TestMeetingDetailAllTabsAndActions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			mb, srv := newMockMeetingsBackend(t)
			defer srv.Close()

			store := state.NewStore()
			store.SetDark(dark)
			client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
			page := NewPage(store, client)
			defer page.Close()

			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(theme.UITheme(dark))
				page.View(c)
			}, 1280, 900)

			waitUntil(t, tt, 3*time.Second, "meeting list loaded", func() bool {
				return tt.HasText("Q4 架构评审与音频路线图")
			})

			// Select meeting from left list
			if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
				t.Fatalf("[%s] select meeting: %v", mode, err)
			}
			tt.Frame()

			// --- Tab 1: 纪要与决策 (minutes) ---
			for _, expect := range []string{"保存纪要", "生成纪要", "智能分诊", "导出 Markdown", "议题脉络", "关键决策"} {
				if !tt.HasText(expect) {
					t.Fatalf("[%s] minutes tab missing %q; texts=%v", mode, expect, tt.Texts())
				}
			}

			if err := tt.Click("保存纪要"); err != nil {
				t.Fatalf("[%s] click 保存纪要: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "SaveMeeting called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.saveCalls >= 1
			})

			if err := tt.Click("生成纪要"); err != nil {
				t.Fatalf("[%s] click 生成纪要: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "SummarizeMeeting updated markdown", func() bool {
				mb.mu.Lock()
				calls := mb.summarizeCalls
				mb.mu.Unlock()
				return calls >= 1 && tt.HasText("AI 最新纪要")
			})

			if err := tt.Click("智能分诊"); err != nil {
				t.Fatalf("[%s] click 智能分诊: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "TriageMeeting result visible", func() bool {
				mb.mu.Lock()
				calls := mb.triageCalls
				mb.mu.Unlock()
				return calls >= 1 && tt.HasText("智能分诊结果")
			})

			if err := tt.Click("导出 Markdown"); err != nil {
				t.Fatalf("[%s] click 导出 Markdown: %v", mode, err)
			}

			// --- Tab 2: 实时转写 (transcript) ---
			if err := tt.Click("实时转写"); err != nil {
				t.Fatalf("[%s] click 实时转写 tab: %v", mode, err)
			}
			tt.Frame()
			if !tt.HasText("00:12") || !tt.HasText("00:45") || !tt.HasText("王工") {
				t.Fatalf("[%s] transcript tab missing segments; texts=%v", mode, tt.Texts())
			}
			// Click-to-seek on 00:45 segment
			if err := tt.Click("定位到 00:45"); err != nil {
				t.Fatalf("[%s] click transcript segment 00:45: %v", mode, err)
			}
			tt.Frame()
			if page.highlightedSegmentID != "seg-2" {
				t.Fatalf("[%s] expected highlightedSegmentID == seg-2, got %q", mode, page.highlightedSegmentID)
			}

			// --- Tab 3: 待办事项 (actions) ---
			if err := tt.Click("待办事项"); err != nil {
				t.Fatalf("[%s] click 待办事项 tab: %v", mode, err)
			}
			tt.Frame()
			if !tt.HasText("完成音频波形播放器单元测试") {
				t.Fatalf("[%s] actions tab missing action item; texts=%v", mode, tt.Texts())
			}
			// Toggle checkbox
			if err := tt.Click("切换待办 完成音频波形播放器单元测试"); err != nil {
				t.Fatalf("[%s] toggle action item: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "ToggleMeetingActionItem called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.patchActCalls >= 1
			})
			// Inline edit & save
			if err := tt.Click("编辑"); err != nil {
				t.Fatalf("[%s] click action 编辑: %v", mode, err)
			}
			tt.Frame()
			if err := tt.Click("保存待办"); err != nil {
				t.Fatalf("[%s] click 保存待办: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "PatchMeetingActionItem called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.patchActCalls >= 2
			})
			// Delete action item
			if err := tt.Click("删除"); err != nil {
				t.Fatalf("[%s] click action 删除: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "DeleteMeetingActionItem called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.delActCalls >= 1
			})

			// --- Tab 4: 录音设置与声纹 (settings) ---
			if err := tt.Click("录音设置与声纹"); err != nil {
				t.Fatalf("[%s] click 录音设置与声纹 tab: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "settings and speaker profiles visible", func() bool {
				return tt.HasText("会议总结模型与自动化配置") && tt.HasText("本地语音识别") && tt.HasText("声纹说话人档案 (2)")
			})

			// Test settings connectivity
			if err := tt.Click("测试连接"); err != nil {
				t.Fatalf("[%s] click 测试连接: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "TestMeetingSettings result shown", func() bool {
				mb.mu.Lock()
				calls := mb.testSetCalls
				mb.mu.Unlock()
				return calls == 1 && tt.HasText("连接正常 · deepseek-chat (42ms)")
			})

			// Save settings
			if err := tt.Click("保存设置"); err != nil {
				t.Fatalf("[%s] click 保存设置: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "SaveMeetingSettings called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.saveSetCalls == 1
			})

			// Toggle Local TTS plugin
			if err := tt.Click("启用 本地语音合成"); err != nil {
				t.Fatalf("[%s] toggle local TTS plugin: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "SetLocalTTSPlugin called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.pluginPutCalls["local-tts"] == 1
			})

			// Rename speaker profile inline
			if err := tt.Click("重命名"); err != nil {
				t.Fatalf("[%s] click speaker 重命名: %v", mode, err)
			}
			tt.Frame()
			if err := tt.Click("保存名称"); err != nil {
				t.Fatalf("[%s] click speaker 保存名称: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "RenameSpeakerProfile called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.renameProfCalls == 1
			})

			// Delete speaker profile with confirmation
			if err := tt.Click("删除声纹"); err != nil {
				t.Fatalf("[%s] click 删除声纹: %v", mode, err)
			}
			tt.Frame()
			if err := tt.Click("确认删除声纹"); err != nil {
				t.Fatalf("[%s] click 确认删除声纹: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "DeleteSpeakerProfile called", func() bool {
				mb.mu.Lock()
				defer mb.mu.Unlock()
				return mb.deleteProfCalls == 1
			})
		})
	}
}

func TestWaveformPlayerPeaksCanvasSpeedScrubAndFallbacks(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			_, srv := newMockMeetingsBackend(t)
			defer srv.Close()

			store := state.NewStore()
			store.SetDark(dark)
			client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
			page := NewPage(store, client)
			defer page.Close()

			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(theme.UITheme(dark))
				page.View(c)
			}, 1280, 820)

			waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
				return tt.HasText("Q4 架构评审与音频路线图")
			})

			// Select meeting 1 (valid 2s PCM WAV attachment)
			if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
				t.Fatalf("[%s] click meeting 1: %v", mode, err)
			}
			waitUntil(t, tt, 4*time.Second, "WAV peaks decoded off UI thread", func() bool {
				ws := page.player.snapshot()
				return !ws.Loading && ws.HasPlayer && len(ws.Peaks) > 0
			})

			ws := page.player.snapshot()
			if !ws.PreservesPitch {
				t.Fatalf("[%s] expected SetPreservesPitch(true) by default", mode)
			}
			if ws.Duration < 1500*time.Millisecond {
				t.Fatalf("[%s] expected ~2s WAV duration, got %v", mode, ws.Duration)
			}

			// Verify waveform canvas drew non-zero bounds & image without panics
			rect, found := tt.Find("音频波形进度条")
			if !found || rect.W <= 20 || rect.H <= 10 {
				t.Fatalf("[%s] expected rendered waveform canvas rect, found=%v rect=%+v", mode, found, rect)
			}
			if img := tt.Image(); img == nil || img.Bounds().Empty() {
				t.Fatalf("[%s] expected non-empty rendered frame image", mode)
			}

			// Click pitch-preserved speed chips: 1.25x, 1.5x, 2.0x, 1.0x
			for _, tc := range []struct {
				label string
				want  float64
			}{
				{"1.25x", 1.25},
				{"1.5x", 1.5},
				{"2.0x", 2.0},
				{"1.0x", 1.0},
			} {
				if err := tt.Click(tc.label); err != nil {
					t.Fatalf("[%s] click speed %s: %v", mode, tc.label, err)
				}
				tt.Frame()
				cur := page.player.snapshot()
				if cur.Speed != tc.want || !cur.PreservesPitch {
					t.Fatalf("[%s] after clicking %s: got speed=%v preserve=%v", mode, tc.label, cur.Speed, cur.PreservesPitch)
				}
			}

			// Click at 50% width of waveform canvas -> should scrub position near ~1s
			tt.ClickAt(rect.X+rect.W*0.5, rect.Y+rect.H*0.5)
			tt.Frame()
			scrubbed := page.player.snapshot().Position
			if scrubbed < 500*time.Millisecond || scrubbed > 1500*time.Millisecond {
				t.Fatalf("[%s] expected waveform scrub near 1s, got %v", mode, scrubbed)
			}

			// Toggle Play -> Pause cleanly (gracefully works even with no audio hardware)
			if err := tt.Click("播放"); err != nil {
				t.Fatalf("[%s] click 播放: %v", mode, err)
			}
			tt.Frame()
			if err := tt.Click("暂停"); err != nil {
				t.Fatalf("[%s] click 暂停: %v", mode, err)
			}
			tt.Frame()

			// Switch to meeting 2 (unsupported MP3 format) -> MUST NOT panic, must display graceful fallback!
			if err := tt.Click("客户需求访谈（待整理）"); err != nil {
				t.Fatalf("[%s] click meeting 2: %v", mode, err)
			}
			waitUntil(t, tt, 3*time.Second, "unsupported MP3 graceful fallback", func() bool {
				ws2 := page.player.snapshot()
				return !ws2.Loading && ws2.ErrorMessage != ""
			})
			tt.Frame()
			if !tt.HasText("外部播放") {
				t.Fatalf("[%s] expected 外部播放 fallback button for unsupported audio", mode)
			}

			// Direct corrupt/empty byte safety checks
			for _, raw := range [][]byte{nil, {}, []byte("not-an-audio-file"), []byte("RIFF\x00\x00\x00\x00WAVEfmt ")} {
				res := decodeAudioAndPeaks(raw, 1.5, true)
				if res.err == nil {
					t.Fatalf("expected error for malformed/empty audio input %q", string(raw))
				}
			}
		})
	}
}

func TestSidebarFiltersAndDeleteConfirmation(t *testing.T) {
	mb, srv := newMockMeetingsBackend(t)
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := NewPage(store, client)
	defer page.Close()

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.View(c)
	}, 1200, 760)

	waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
		return tt.HasText("Q4 架构评审与音频路线图") && tt.HasText("客户需求访谈（待整理）")
	})

	// Filter to 待整理 -> only mtg-2 visible
	if err := tt.Click("待整理"); err != nil {
		t.Fatalf("click 待整理: %v", err)
	}
	tt.Frame()
	if tt.HasText("Q4 架构评审与音频路线图") || !tt.HasText("客户需求访谈（待整理）") {
		t.Fatalf("expected only 待整理 meeting visible; texts=%v", tt.Texts())
	}

	// Filter to 已完成 -> only mtg-1 visible
	if err := tt.Click("已完成"); err != nil {
		t.Fatalf("click 已完成: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Q4 架构评审与音频路线图") || tt.HasText("客户需求访谈（待整理）") {
		t.Fatalf("expected only 已完成 meeting visible; texts=%v", tt.Texts())
	}

	// Back to 全部
	if err := tt.Click("全部"); err != nil {
		t.Fatalf("click 全部: %v", err)
	}
	tt.Frame()

	// 2-step delete confirmation for mtg-2
	if err := tt.Click("删除会议 客户需求访谈（待整理）"); err != nil {
		t.Fatalf("click delete trigger: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认删除") {
		t.Fatalf("expected inline delete confirmation prompt")
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "DeleteMeeting completed", func() bool {
		mb.mu.Lock()
		calls := mb.deleteCalls
		mb.mu.Unlock()
		return calls == 1 && !tt.HasText("客户需求访谈（待整理）")
	})
}

func TestFormatHelpersAndPairingCode(t *testing.T) {
	if got := formatClock(65); got != "01:05" {
		t.Fatalf("formatClock(65) = %q, want 01:05", got)
	}
	if got := formatClock(3661); got != "1:01:01" {
		t.Fatalf("formatClock(3661) = %q, want 1:01:01", got)
	}
	code := buildCompanionPairingCode("https://astrorder.example.com/", "tok-123", "公司笔记本")
	if !strings.HasPrefix(code, "astrorder-companion://pair?") || !strings.Contains(code, "token=tok-123") {
		t.Fatalf("unexpected pairing code: %q", code)
	}
	if !isLoopbackURL("http://127.0.0.1:30001") || isLoopbackURL("https://astrorder.example.com") {
		t.Fatalf("isLoopbackURL check failed")
	}
	md := buildExportMarkdown(api.MeetingRecord{
		Title:       "周会",
		MeetingDate: "2026-12-28",
		Summary:     "对齐进度",
		Decisions:   []string{"周五发版"},
	})
	if !strings.Contains(md, "# 周会") || !strings.Contains(md, "周五发版") {
		t.Fatalf("unexpected exported markdown: %q", md)
	}
}

func TestAuditMeetingSnapshot1440x900(t *testing.T) {
	outDir := os.Getenv("AUDIT_SNAPSHOT_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}

	_, srv := newMockMeetingsBackend(t)
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := NewPage(store, client)
	defer page.Close()

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.View(c)
	}, 1440, 900)

	waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
		return tt.HasText("Q4 架构评审与音频路线图") && tt.HasText("远程音频伴侣")
	})

	// Capture Blank New Meeting Welcome View snapshot before selecting a meeting
	tt.Frame()
	if bf, err := os.Create(filepath.Join(outDir, "audit_meetings_blank.png")); err == nil {
		_ = png.Encode(bf, tt.Image())
		_ = bf.Close()
	}

	// Select the rich meeting so dual-pane editorial studio (left history rail + waveform player + live transcript timeline + structured minutes/decisions/action items) is captured!
	if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
		t.Fatalf("select meeting for audit snapshot: %v", err)
	}
	waitUntil(t, tt, 4*time.Second, "waveform peaks decoded", func() bool {
		ws := page.player.snapshot()
		return !ws.Loading && ws.HasPlayer && len(ws.Peaks) > 0 && tt.HasText("转写时间轴")
	})
	tt.Frame()

	f, err := os.Create(filepath.Join(outDir, "audit_meetings.png"))
	if err != nil {
		t.Fatalf("create audit_meetings.png: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode audit_meetings.png: %v", err)
	}

	// Capture Transcript Tab snapshot (with speaker filter/batch bar, whispers, timestamped segments)
	if err := tt.Click("实时转写"); err == nil {
		tt.Frame()
		if tf, err := os.Create(filepath.Join(outDir, "audit_meetings_transcript.png")); err == nil {
			_ = png.Encode(tf, tt.Image())
			_ = tf.Close()
		}
	}

	// Capture Settings Tab snapshot (with AI provider chips, cadence presets, speaker enrollment)
	if err := tt.Click("录音设置与声纹"); err == nil {
		tt.Frame()
		if sf, err := os.Create(filepath.Join(outDir, "audit_meetings_settings.png")); err == nil {
			_ = png.Encode(sf, tt.Image())
			_ = sf.Close()
		}
	}

	// Capture Dark Mode Minutes Studio snapshot
	store.SetDark(true)
	page.SetTab(TabMinutes)
	ttDark := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(true))
		page.View(c)
	}, 1440, 900)
	ttDark.Frame()
	if df, err := os.Create(filepath.Join(outDir, "audit_meetings_dark.png")); err == nil {
		_ = png.Encode(df, ttDark.Image())
		_ = df.Close()
	}
}

func TestParityImportAudioRetranscribeAndWaveformExtras(t *testing.T) {
	mb, srv := newMockMeetingsBackend(t)
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := NewPage(store, client)
	defer page.Close()

	page.pickAudioFileFn = func() (pickedFile, error) {
		return pickedFile{Name: "sync-review.wav", Data: mb.wavBytes}, nil
	}
	var savedFileName string
	var savedBytesLen int
	page.saveFileFn = func(_, suggestedName, _ string, data []byte) (bool, string, error) {
		savedFileName = suggestedName
		savedBytesLen = len(data)
		return true, "/tmp/" + suggestedName, nil
	}

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.View(c)
	}, 1440, 900)

	waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
		return tt.HasText("Q4 架构评审与音频路线图") && tt.HasText("导入音频")
	})

	// 1. Import local audio -> diarized transcription + auto-save + summarize
	if err := tt.Click("导入音频"); err != nil {
		t.Fatalf("click 导入音频: %v", err)
	}
	waitUntil(t, tt, 4*time.Second, "diarized import completed", func() bool {
		mb.mu.Lock()
		tc := mb.transcribeMtgCalls
		sc := mb.summarizeCalls
		mb.mu.Unlock()
		return tc == 1 && sc >= 1 && tt.HasText("sync-review")
	})

	// 2. Fallback to /api/v1/audio/transcriptions when diarized endpoint fails
	mb.mu.Lock()
	mb.failDiarizedTransc = true
	mb.mu.Unlock()
	page.pickAudioFileFn = func() (pickedFile, error) {
		return pickedFile{Name: "fallback-call.wav", Data: mb.wavBytes}, nil
	}
	if err := tt.Click("导入音频"); err != nil {
		t.Fatalf("click 导入音频 (fallback): %v", err)
	}
	waitUntil(t, tt, 4*time.Second, "fallback transcription completed", func() bool {
		mb.mu.Lock()
		rc := mb.transcribeRawCalls
		mb.mu.Unlock()
		return rc == 1
	})

	// 3. Select mtg-1 -> verify 0.75x speed, +15s/-15s skip, download audio, and re-transcribe
	mb.mu.Lock()
	mb.failDiarizedTransc = false
	mb.mu.Unlock()
	if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
		t.Fatalf("select mtg-1: %v", err)
	}
	waitUntil(t, tt, 4*time.Second, "WAV decoded", func() bool {
		ws := page.player.snapshot()
		return !ws.Loading && ws.HasPlayer
	})

	if err := tt.Click("0.75x"); err != nil {
		t.Fatalf("click 0.75x: %v", err)
	}
	tt.Frame()
	if got := page.player.snapshot().Speed; got != 0.75 {
		t.Fatalf("expected speed 0.75, got %v", got)
	}
	if err := tt.Click("+15s"); err != nil {
		t.Fatalf("click +15s: %v", err)
	}
	tt.Frame()
	if err := tt.Click("-15s"); err != nil {
		t.Fatalf("click -15s: %v", err)
	}
	tt.Frame()

	if err := tt.Click("下载音频"); err != nil {
		t.Fatalf("click 下载音频: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "audio saved via dialog hook", func() bool {
		return savedFileName == "review-session.wav" && savedBytesLen > 0
	})

	if err := tt.Click("重新转写"); err != nil {
		t.Fatalf("click 重新转写: %v", err)
	}
	waitUntil(t, tt, 4*time.Second, "re-transcribe hit backend", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.transcribeMtgCalls >= 3
	})
}

func TestParityTranscriptSpeakerRenameEditBookmarkAndWhispers(t *testing.T) {
	mb, srv := newMockMeetingsBackend(t)
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := NewPage(store, client)
	defer page.Close()

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.View(c)
	}, 1440, 900)

	waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
		return tt.HasText("Q4 架构评审与音频路线图")
	})
	if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
		t.Fatalf("select mtg-1: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "whispers loaded", func() bool {
		return tt.HasText("识海实时提示")
	})

	// Switch to Transcript tab
	if err := tt.Click("实时转写"); err != nil {
		t.Fatalf("click 实时转写: %v", err)
	}
	tt.Frame()

	// 1. Record commitment from Noosphere whisper -> saves action item + captures Noosphere memory
	if err := tt.Click("记录为承诺"); err != nil {
		t.Fatalf("click 记录为承诺: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "commitment captured in noosphere", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.captureMemCalls == 1
	})

	// 2. Toggle Plain Text vs Timestamped view
	if err := tt.Click("连续纯文本"); err != nil {
		t.Fatalf("click 连续纯文本: %v", err)
	}
	tt.Frame()
	if err := tt.Click("带时间戳"); err != nil {
		t.Fatalf("click 带时间戳: %v", err)
	}
	tt.Frame()

	// 3. Inline per-segment speaker rename + Remember Voiceprint
	page.mu.Lock()
	page.diarizationSessionID = "diar-sess-1"
	page.mu.Unlock()
	if err := tt.Click("修改发言人 王工"); err != nil {
		t.Fatalf("click 修改发言人 王工: %v", err)
	}
	tt.Frame()
	page.editingSpeakerText = "王总"
	page.editingSpeakerSaveVp = true
	tt.Frame()
	if err := tt.Click("确定发言人"); err != nil {
		t.Fatalf("click 确定发言人: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "speaker renamed and enrolled", func() bool {
		mb.mu.Lock()
		ec := mb.enrollSessionCalls
		mb.mu.Unlock()
		return ec == 1 && tt.HasText("王总")
	})

	// 4. Inline segment text edit
	if err := tt.Click("编辑片段 00:45"); err != nil {
		t.Fatalf("click 编辑片段 00:45: %v", err)
	}
	tt.Frame()
	page.editingSegText = "WSOLA 开启后 2.0x 人声依然自然。"
	tt.Frame()
	if err := tt.Click("保存转写"); err != nil {
		t.Fatalf("click 保存转写: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "edited transcript text visible", func() bool {
		return tt.HasText("WSOLA 开启后 2.0x 人声依然自然。")
	})

	// 5. Toggle segment bookmark
	if err := tt.Click("取消片段重点 00:45"); err != nil {
		t.Fatalf("click 取消片段重点 00:45: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "bookmark toggled off", func() bool {
		return tt.HasText("标记片段重点 00:45") || !tt.HasText("重点标记")
	})

	// 6. Batch speaker rename via speaker filter pill
	if err := tt.Click("● 王总 · 1"); err != nil {
		t.Fatalf("click speaker filter pill: %v", err)
	}
	tt.Frame()
	page.speakerBatchRename = "王首席"
	tt.Frame()
	if err := tt.Click("改名 (1)"); err != nil {
		t.Fatalf("click 改名 (1): %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "batch speaker rename applied", func() bool {
		return tt.HasText("王首席")
	})
}

func TestParityMinutesAttachmentsWorkspaceExportAndShareToChat(t *testing.T) {
	mb, srv := newMockMeetingsBackend(t)
	defer srv.Close()

	store := state.NewStore()
	store.Update(func(st *state.State) {
		st.Projects = []api.Project{
			{ID: "proj-1", ProjectID: "proj-astr", ProjectName: "星序主仓", Workspace: "/work/astrorder"},
		}
		st.Sessions["codex:sess-1"] = api.Session{
			ID:          "sess-1",
			AgentID:     "codex",
			Title:       "后端架构推进",
			ProjectName: "星序主仓",
			UpdatedAt:   "2026-12-29T01:00:00Z",
		}
	})

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := NewPage(store, client)
	defer page.Close()

	page.pickAttachFilesFn = func() ([]pickedFile, error) {
		return []pickedFile{
			{Name: "architecture-board.png", Data: []byte("\x89PNG\r\n\x1a\nfake")},
		}, nil
	}
	var exportedMarkdown string
	page.saveFileFn = func(_, _, _ string, data []byte) (bool, string, error) {
		exportedMarkdown = string(data)
		return true, "/tmp/export.md", nil
	}

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.View(c)
	}, 1440, 1280)

	waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
		return tt.HasText("Q4 架构评审与音频路线图")
	})
	if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
		t.Fatalf("select mtg-1: %v", err)
	}
	tt.Frame()

	// 1. Link workspace
	if err := tt.Click("关联工作空间…"); err != nil {
		t.Fatalf("click 关联工作空间…: %v", err)
	}
	tt.Frame()
	if err := tt.Click("星序主仓"); err != nil {
		t.Fatalf("pick workspace 星序主仓: %v", err)
	}
	tt.Frame()
	if page.editProjectKey != "proj-astr" || page.editWorkspace != "/work/astrorder" {
		t.Fatalf("expected linked workspace, got key=%q ws=%q", page.editProjectKey, page.editWorkspace)
	}

	// 2. Scoped Markdown Export (完整版) -> invokes saveFileFn with combined minutes + transcript
	if err := tt.Click("完整版"); err != nil {
		t.Fatalf("click 完整版: %v", err)
	}
	tt.Frame()
	if err := tt.Click("导出 Markdown"); err != nil {
		t.Fatalf("click 导出 Markdown: %v", err)
	}
	if !strings.Contains(exportedMarkdown, "会议结论") || !strings.Contains(exportedMarkdown, "原始转写稿") {
		t.Fatalf("expected combined export to include minutes & transcript, got: %q", exportedMarkdown)
	}

	// 3. Upload image attachment -> opens native Lightbox on click -> remove attachment
	if err := tt.Click("添加附件"); err != nil {
		t.Fatalf("click 添加附件: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "attachment uploaded", func() bool {
		mb.mu.Lock()
		uc := mb.uploadAttCalls
		mb.mu.Unlock()
		return uc == 1 && tt.HasText("architecture-board.png")
	})
	if err := tt.Click("预览图片 architecture-board.png"); err != nil {
		t.Fatalf("click 预览图片: %v", err)
	}
	var lbOpen bool
	store.Read(func(st *state.State) { lbOpen = st.Lightbox.Open })
	if !lbOpen {
		t.Fatalf("expected Lightbox to open for image attachment preview")
	}

	// 4. Share meeting minutes to AI Chat via Session Picker Modal
	if err := tt.Click("发送到对话"); err != nil {
		t.Fatalf("click 发送到对话: %v", err)
	}
	tt.Frame()
	if !tt.HasText("发送到 AI 对话协助处理") || !tt.HasText("后端架构推进") {
		t.Fatalf("expected dispatch chat modal with session; texts=%v", tt.Texts())
	}
	if err := tt.Click("派发至对话 后端架构推进"); err != nil {
		t.Fatalf("pick session in dispatch modal: %v", err)
	}
	tt.Frame()
	var route state.Route
	var composerIn string
	store.Read(func(st *state.State) {
		route = st.ActiveRoute
		composerIn = st.Composer.Input
	})
	if route != state.RouteChat || !strings.Contains(composerIn, "Q4 架构评审与音频路线图") {
		t.Fatalf("expected navigation to RouteChat with meeting prompt, got route=%q input=%q", route, composerIn)
	}
}

func TestParityActionsInboxSyncAndQuickModelConfigModal(t *testing.T) {
	mb, srv := newMockMeetingsBackend(t)
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := NewPage(store, client)
	defer page.Close()

	page.pickSpeakerSampleFn = func() (pickedFile, error) {
		return pickedFile{Name: "zhangsan.wav", Data: mb.wavBytes}, nil
	}

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.View(c)
	}, 1440, 900)

	waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
		return tt.HasText("Q4 架构评审与音频路线图") && tt.HasText("总结模型设置")
	})

	// 1. Sidebar sort cycle + inline rename + collapse toggle
	if err := tt.Click("按日期"); err != nil {
		t.Fatalf("click sort cycle: %v", err)
	}
	tt.Frame()
	if page.sortBy != SortByDuration {
		t.Fatalf("expected sortBy=%q, got %q", SortByDuration, page.sortBy)
	}
	if err := tt.Click("重命名会议 客户需求访谈（待整理）"); err != nil {
		t.Fatalf("click sidebar rename: %v", err)
	}
	tt.Frame()
	page.renameMeetingDraft = "客户深度需求访谈"
	tt.Frame()
	if err := tt.Click("保存标题"); err != nil {
		t.Fatalf("click 保存标题: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "sidebar inline rename saved", func() bool {
		return tt.HasText("客户深度需求访谈")
	})

	// 2. Open Quick Model Config Modal from top toolbar -> pick provider -> fetch models -> 20s cadence -> restart ASR -> save
	if err := tt.Click("总结模型设置"); err != nil {
		t.Fatalf("click 总结模型设置: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "model config modal open", func() bool {
		return tt.HasText("会议总结模型与语音转写配置") && tt.HasText("指定供应商")
	})
	if err := tt.Click("指定供应商"); err != nil {
		t.Fatalf("click 指定供应商: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Google Gemini（Gemini）"); err != nil {
		t.Fatalf("click provider chip: %v", err)
	}
	tt.Frame()
	if err := tt.Click("拉取模型列表"); err != nil {
		t.Fatalf("click 拉取模型列表: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "provider models fetched", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.fetchModelsCalls == 1 && tt.HasText("gemini-2.5-pro")
	})
	if err := tt.Click("20s"); err != nil {
		t.Fatalf("click 20s cadence: %v", err)
	}
	tt.Frame()
	if err := tt.Click("重启引擎"); err != nil {
		t.Fatalf("click 重启引擎: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "local voice restarted", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.pluginPutCalls["local-voice"] >= 2
	})
	if err := tt.Click("保存配置"); err != nil {
		t.Fatalf("click 保存配置: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "settings saved from modal", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.saveSetCalls >= 1 && !page.modelConfigModalOpen
	})

	// 3. Actions tab: sync-to-todo inbox toggle
	if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
		t.Fatalf("select mtg-1: %v", err)
	}
	if err := tt.Click("待办事项"); err != nil {
		t.Fatalf("click 待办事项: %v", err)
	}
	tt.Frame()
	if err := tt.Click("同步待办 完成音频波形播放器单元测试"); err != nil {
		t.Fatalf("click inbox sync toggle: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "track_in_inbox patched", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.lastTrackInInbox != nil && !*mb.lastTrackInInbox
	})

	// 4. Settings tab: enroll speaker profile from audio sample
	if err := tt.Click("录音设置与声纹"); err != nil {
		t.Fatalf("click 录音设置与声纹: %v", err)
	}
	tt.Frame()
	page.enrollSpeakerName = "张三"
	tt.Frame()
	if err := tt.Click("上传声纹样本"); err != nil {
		t.Fatalf("click 上传声纹样本: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "speaker enrolled from audio sample", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		return mb.enrollAudioCalls == 1 && tt.HasText("张三")
	})
}

func TestDualPaneSpeakerRenameVoiceprintAndCapsuleCallbacks(t *testing.T) {
	mb, srv := newMockMeetingsBackend(t)
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	page := NewPage(store, client)
	defer page.Close()

	// Track capsule callback invocations when recording starts/resumes/stops from Meetings page.
	var (
		cbMu          sync.Mutex
		cbStatuses    []api.NativeRecordingStatus
		cbUserInit    []bool
		toggleCalls   int
		capsuleIsOpen bool
	)
	page.SetCapsuleCallbacks(CapsuleCallbacks{
		OnRecordingStatus: func(st api.NativeRecordingStatus, userInitiated bool) {
			cbMu.Lock()
			cbStatuses = append(cbStatuses, st)
			cbUserInit = append(cbUserInit, userInitiated)
			if userInitiated && isRecordingState(st.State) {
				capsuleIsOpen = true
			} else if !isRecordingState(st.State) {
				capsuleIsOpen = false
			}
			cbMu.Unlock()
		},
		OnToggleCapsule: func() {
			cbMu.Lock()
			toggleCalls++
			capsuleIsOpen = !capsuleIsOpen
			cbMu.Unlock()
		},
		IsCapsuleVisible: func() bool {
			cbMu.Lock()
			defer cbMu.Unlock()
			return capsuleIsOpen
		},
	})

	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(theme.UITheme(false))
		page.View(c)
	}, 1440, 900)

	waitUntil(t, tt, 3*time.Second, "meetings loaded", func() bool {
		return tt.HasText("Q4 架构评审与音频路线图")
	})

	// 1. Select meeting on default Dual-Pane Minutes tab (TabMinutes)
	if err := tt.Click("Q4 架构评审与音频路线图"); err != nil {
		t.Fatalf("select mtg-1: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "dual-pane transcript timeline visible", func() bool {
		return tt.HasText("转写时间轴") && tt.HasText("声纹库 (2)")
	})

	// Set active diarization session so inline "记住声纹" checkbox is active in Dual-Pane left transcript column
	page.mu.Lock()
	page.diarizationSessionID = "diar-dual-1"
	page.mu.Unlock()
	tt.Frame()

	// 2. Click speaker badge RIGHT IN Dual-Pane Minutes left transcript column (WITHOUT switching to Transcript tab!)
	if err := tt.Click("修改发言人 王工"); err != nil {
		t.Fatalf("click dual-pane speaker badge 修改发言人 王工: %v", err)
	}
	tt.Frame()
	if !tt.HasText("同步替换同发言人") || !tt.HasText("记住声纹") || !tt.HasText("确定发言人") {
		t.Fatalf("expected inline speaker editor + 记住声纹 open in Dual-Pane Minutes view; texts=%v", tt.Texts())
	}

	// Type new speaker name & toggle 记住声纹 checkbox
	page.editingSpeakerText = "王总"
	page.editingSpeakerSaveVp = true
	tt.Frame()

	// Capture full-window 1440x900 verification screenshot of Dual-Pane Minutes with Speaker Rename + 记住声纹 open!
	snapDir := "/home/luwei/.gemini/antigravity-cli/brain/6b9e791f-f62b-4efe-85fa-10e2f99a6685/snapshots"
	if err := os.MkdirAll(snapDir, 0o755); err == nil {
		if f, err := os.Create(filepath.Join(snapDir, "audit_meetings_dualpane_speaker_voiceprint.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// Commit speaker rename + voiceprint enrollment from Dual-Pane!
	if err := tt.Click("确定发言人"); err != nil {
		t.Fatalf("click 确定发言人 in dual-pane: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "dual-pane speaker renamed and enrolled", func() bool {
		mb.mu.Lock()
		ec := mb.enrollSessionCalls
		sc := mb.saveCalls
		mb.mu.Unlock()
		return ec == 1 && sc >= 1 && tt.HasText("王总") && tt.HasText("声纹库 (3)")
	})

	// 3. Batch rename directly inside Dual-Pane left transcript column via speaker filter pill
	if err := tt.Click("● 王总 · 1"); err != nil {
		t.Fatalf("click dual-pane speaker filter chip: %v", err)
	}
	tt.Frame()
	page.speakerBatchRename = "王架构师"
	tt.Frame()
	if err := tt.Click("改名 (1)"); err != nil {
		t.Fatalf("click dual-pane batch rename 改名 (1): %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "dual-pane batch rename applied", func() bool {
		return tt.HasText("王架构师")
	})

	// 4. Starting recording from Meetings page triggers CapsuleCallbacks with userInitiated=true
	if err := tt.Click("开始录音"); err != nil {
		t.Fatalf("click 开始录音: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "capsule callback notified on start", func() bool {
		cbMu.Lock()
		defer cbMu.Unlock()
		for i, st := range cbStatuses {
			if st.State == "recording" && cbUserInit[i] {
				return true
			}
		}
		return false
	})

	// Clicking toolbar "悬浮胶囊" invokes OnToggleCapsule
	tt.Frame()
	if err := tt.Click("悬浮胶囊"); err != nil {
		t.Fatalf("click toolbar 悬浮胶囊: %v", err)
	}
	cbMu.Lock()
	tc := toggleCalls
	cbMu.Unlock()
	if tc != 1 {
		t.Fatalf("expected OnToggleCapsule called once, got %d", tc)
	}

	// 5. Historical meeting without diarizationSessionID still surfaces discoverable voiceprint actions
	page.StopRecording()
	waitUntil(t, tt, 3*time.Second, "recording stopped", func() bool {
		return !page.IsRecordingActive()
	})
	page.mu.Lock()
	page.diarizationSessionID = ""
	page.mu.Unlock()
	if err := tt.Click("修改发言人 王架构师"); err != nil {
		t.Fatalf("click speaker on historical meeting: %v", err)
	}
	tt.Frame()
	if !tt.HasText("上传样本记声纹") || !tt.HasText("重转写提声纹") {
		t.Fatalf("expected discoverable voiceprint enrollment actions on historical meeting; texts=%v", tt.Texts())
	}
	// Rename without enrolling voiceprint -> stale ProfileID must NOT stick to unrelated new speaker name
	page.editingSpeakerText = "赵明"
	page.editingSpeakerSaveVp = false
	tt.Frame()
	if err := tt.Click("确定发言人"); err != nil {
		t.Fatalf("click 确定发言人 to rename to 赵明: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, "speaker renamed to 赵明 with stale ProfileID cleared", func() bool {
		mb.mu.Lock()
		defer mb.mu.Unlock()
		for _, m := range mb.meetings {
			if m.ID == "mtg-1" {
				for _, s := range m.Segments {
					if s.ID == "seg-2" {
						return s.Speaker == "赵明" && s.ProfileID == ""
					}
				}
			}
		}
		return false
	})
}
