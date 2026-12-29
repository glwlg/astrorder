package meetings

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
)

func TestBuildWAVTranscodeURL(t *testing.T) {
	cases := []struct {
		raw    string
		want   string
		wantOK bool
	}{
		{
			raw:    "/api/v1/attachments/att-mp3-1",
			want:   "/api/v1/attachments/att-mp3-1?format=wav",
			wantOK: true,
		},
		{
			raw:    "/api/v1/attachments/att-mp3-1?download=0",
			want:   "/api/v1/attachments/att-mp3-1?download=0&format=wav",
			wantOK: true,
		},
		{
			raw:    "/api/v1/attachments/att-mp3-1?format=wav",
			want:   "",
			wantOK: false,
		},
		{
			raw:    "/api/v1/meetings/mtg-42/audio",
			want:   "/api/v1/meetings/mtg-42/audio?format=wav",
			wantOK: true,
		},
		{
			raw:    "http://127.0.0.1:30001/api/v1/meetings/mtg-42/audio",
			want:   "http://127.0.0.1:30001/api/v1/meetings/mtg-42/audio?format=wav",
			wantOK: true,
		},
		{
			raw:    "/api/v1/meetings/mtg-42/audio?format=WAV",
			want:   "",
			wantOK: false,
		},
		{
			raw:    "https://cdn.example.com/external.mp3",
			want:   "",
			wantOK: false,
		},
		{
			raw:    "",
			want:   "",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		got, ok := buildWAVTranscodeURL(tc.raw)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("buildWAVTranscodeURL(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
		}
	}
}

func waitPlayerReady(t *testing.T, pl *waveformPlayer, timeout time.Duration) waveformSnapshot {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		snap := pl.snapshot()
		if !snap.Loading {
			return snap
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for waveformPlayer to finish loading; snap=%+v", pl.snapshot())
	return waveformSnapshot{}
}

func TestWaveformPlayerAutoTranscodeFallbackMP3AndMeetingsAudio(t *testing.T) {
	wavBytes := synthTestWAV(t)
	fakeMP3 := []byte("ID3\x03\x00\x00\x00\x00\x00\x00\xff\xfb\x90\x00fake-mp3-payload")
	fakeOpus := []byte("OggS\x00\x02fake-opus-stream-bytes")

	cases := []struct {
		name      string
		att       api.MeetingAttachment
		rawBytes  []byte
		wantLabel string
	}{
		{
			name: "attachments mp3 auto fallback to format=wav",
			att: api.MeetingAttachment{
				ID:        "att-mp3",
				Name:      "client-call.mp3",
				MediaType: "audio/mpeg",
				URL:       "/api/v1/attachments/att-mp3",
			},
			rawBytes:  fakeMP3,
			wantLabel: "MP3 · WAV",
		},
		{
			name: "meetings audio opus auto fallback to format=wav",
			att: api.MeetingAttachment{
				ID:        "att-opus",
				Name:      "standup.opus",
				MediaType: "audio/ogg",
				URL:       "/api/v1/meetings/mtg-42/audio",
			},
			rawBytes:  fakeOpus,
			wantLabel: "OPUS · WAV",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var requestedURLs []string

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requestedURLs = append(requestedURLs, r.URL.RequestURI())
				mu.Unlock()

				if r.URL.Query().Get("format") == "wav" {
					w.Header().Set("Content-Type", "audio/wav")
					_, _ = w.Write(wavBytes)
					return
				}
				w.Header().Set("Content-Type", tc.att.MediaType)
				_, _ = w.Write(tc.rawBytes)
			}))
			defer srv.Close()

			client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
			pl := newWaveformPlayer()
			defer pl.close()

			pl.loadFromAttachment(client, tc.att, 0, nil)
			ws := waitPlayerReady(t, pl, 4*time.Second)

			if ws.ErrorMessage != "" {
				t.Fatalf("expected seamless transcode fallback without error, got %q", ws.ErrorMessage)
			}
			if !ws.HasPlayer || len(ws.Peaks) == 0 {
				t.Fatalf("expected decoded player and peaks after WAV transcode fallback, got hasPlayer=%v peaks=%d", ws.HasPlayer, len(ws.Peaks))
			}
			if ws.Duration < 1500*time.Millisecond {
				t.Fatalf("expected ~2s decoded WAV duration, got %v", ws.Duration)
			}
			if ws.FormatLabel != tc.wantLabel {
				t.Fatalf("expected format label %q, got %q", tc.wantLabel, ws.FormatLabel)
			}

			// Verify pitch-preserved speed & seek controls work cleanly on transcoded WAV player.
			pl.setSpeed(1.5)
			pl.seekFraction(0.5)
			ws2 := pl.snapshot()
			if ws2.Speed != 1.5 || !ws2.PreservesPitch {
				t.Fatalf("expected speed=1.5 preservesPitch=true, got speed=%v preserve=%v", ws2.Speed, ws2.PreservesPitch)
			}
			if ws2.Position < 500*time.Millisecond || ws2.Position > 1500*time.Millisecond {
				t.Fatalf("expected seek to ~1s, got %v", ws2.Position)
			}

			mu.Lock()
			gotURLs := append([]string(nil), requestedURLs...)
			mu.Unlock()
			if len(gotURLs) != 2 || gotURLs[0] != tc.att.URL || gotURLs[1] != tc.att.URL+"?format=wav" {
				t.Fatalf("expected exact 2-step fallback fetch [%q, %q], got %v", tc.att.URL, tc.att.URL+"?format=wav", gotURLs)
			}
		})
	}
}

func TestWaveformPlayerTranscodeFallbackMissingFFmpegError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") == "wav" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = w.Write([]byte(`{"detail":"本机未安装 ffmpeg，暂无法实时转码该音频格式为 WAV"}`))
			return
		}
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write([]byte("not-a-valid-native-alac-m4a"))
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	pl := newWaveformPlayer()
	defer pl.close()

	pl.loadFromAttachment(client, api.MeetingAttachment{
		ID:        "att-m4a",
		Name:      "voice-memo.m4a",
		MediaType: "audio/mp4",
		URL:       "/api/v1/attachments/att-m4a",
	}, 120, nil)
	ws := waitPlayerReady(t, pl, 4*time.Second)

	if ws.HasPlayer {
		t.Fatal("expected HasPlayer=false when transcode fails")
	}
	if !strings.Contains(ws.ErrorMessage, "ffmpeg") || !strings.Contains(ws.ErrorMessage, "M4A") {
		t.Fatalf("expected friendly ffmpeg + format error message, got %q", ws.ErrorMessage)
	}
}
