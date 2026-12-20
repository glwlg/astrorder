package live

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestBuildLiveInteractionsURLAndCreateEvent(t *testing.T) {
	if got := BuildLiveInteractionsURL(""); got != "wss://generativelanguage.googleapis.com/v1beta/interactions/live" {
		t.Fatalf("default URL = %q", got)
	}
	if got := BuildLiveInteractionsURL("http://127.0.0.1:9999/v1beta"); got != "ws://127.0.0.1:9999/v1beta/interactions/live" {
		t.Fatalf("local URL = %q", got)
	}

	ev := BuildCreateEvent(DuplexClientConfig{
		Model:             "models/gemini-live-duplex-1",
		Voice:             "Fola",
		ThinkingLevel:     "medium",
		GoogleSearch:      true,
		SystemInstruction: "You are Noosphere",
		Tools: []ToolSpec{
			{Name: "guide_screen", Description: "Draw box", Parameters: map[string]any{"type": "object"}},
		},
	})
	if ev["event_type"] != "interaction.create" || ev["model"] != "gemini-live-duplex-1" || ev["store"] != false {
		t.Fatalf("unexpected create event: %#v", ev)
	}
	gen := ev["generation_config"].(map[string]any)
	if gen["thinking_level"] != "medium" {
		t.Fatalf("unexpected thinking_level: %#v", gen)
	}
	tools := ev["tools"].([]map[string]any)
	if len(tools) != 2 || tools[0]["name"] != "guide_screen" || tools[1]["type"] != "google_search" {
		t.Fatalf("unexpected tools payload: %#v", tools)
	}
}

func TestGeminiDuplexClientHandshakeKeepaliveBargeInToolAndReconnect(t *testing.T) {
	var (
		mu              sync.Mutex
		gotHeaderKey    string
		receivedCreate  bool
		receivedConnect bool
		keepalives      int
		gotToolResult   bool
		connSeq         int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/interactions/live" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		gotHeaderKey = r.Header.Get("x-goog-api-key")
		connSeq++
		seq := connSeq
		mu.Unlock()

		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()

		// Read handshake
		_, raw, err := c.Read(r.Context())
		if err != nil {
			return
		}
		var hs map[string]any
		_ = json.Unmarshal(raw, &hs)

		if seq == 1 {
			mu.Lock()
			receivedCreate = hs["event_type"] == "interaction.create" && hs["model"] == "gemini-live-duplex-1"
			mu.Unlock()
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"interaction.created","interaction_id":"int_abc123"}`))

			// Push audio_out + user barge-in + function_call
			audioB64 := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"output.audio.append","data":"`+audioB64+`"}`))
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"output.transcript.start","transcript_id":"u1","source":"user"}`))
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"function_call","call_id":"c1","name":"guide_screen","arguments":{"kind":"clear"}}`))

			// Wait for at least one keepalive + function_result, then ask client to reconnect!
			for {
				_, msg, err := c.Read(r.Context())
				if err != nil {
					return
				}
				var m map[string]any
				_ = json.Unmarshal(msg, &m)
				if m["event_type"] == "input.audio.append" {
					mu.Lock()
					keepalives++
					mu.Unlock()
				}
				if m["event_type"] == "function_result" && m["call_id"] == "c1" {
					mu.Lock()
					gotToolResult = true
					ka := keepalives
					mu.Unlock()
					if ka >= 1 {
						_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"interaction.requires_reconnection"}`))
						return
					}
				}
				mu.Lock()
				doneBoth := gotToolResult && keepalives >= 1
				mu.Unlock()
				if doneBoth {
					_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"interaction.requires_reconnection"}`))
					return
				}
			}
		} else {
			mu.Lock()
			receivedConnect = hs["event_type"] == "interaction.connect" && hs["id"] == "int_abc123"
			mu.Unlock()
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"interaction.connected","interaction_id":"int_abc123"}`))
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"event_type":"interaction.completed"}`))
		}
	}))
	defer srv.Close()

	client, err := NewGeminiDuplexClient(DuplexClientConfig{
		APIKey:            "AIza-test-secret-key",
		BaseURL:           srv.URL + "/v1beta",
		Model:             DefaultModel,
		Voice:             DefaultVoice,
		ThinkingLevel:     DefaultThinking,
		KeepaliveInterval: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewGeminiDuplexClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	var (
		gotAudio       bool
		gotBargeIn     bool
		gotToolCall    bool
		gotReconnected bool
	)
	client.ReadLoop(ctx, func(ev DuplexEvent) {
		switch ev.Kind {
		case "audio_out":
			if len(ev.Audio) == 4 {
				gotAudio = true
			}
		case "barge_in":
			gotBargeIn = true
		case "tool_call":
			gotToolCall = true
			_ = client.SendToolResult(ctx, ev.CallID, ev.ToolName, map[string]any{"ok": true}, false)
		case "reconnected":
			gotReconnected = true
		}
	})

	mu.Lock()
	defer mu.Unlock()
	if gotHeaderKey != "AIza-test-secret-key" || !receivedCreate || !receivedConnect {
		t.Fatalf("handshake mismatch: key=%q create=%v connect=%v", gotHeaderKey, receivedCreate, receivedConnect)
	}
	if !gotAudio || !gotBargeIn || !gotToolCall || !gotToolResult || !gotReconnected || keepalives < 1 {
		t.Fatalf("missing expected lifecycle events: audio=%v barge=%v tool=%v toolRes=%v recon=%v ka=%d",
			gotAudio, gotBargeIn, gotToolCall, gotToolResult, gotReconnected, keepalives)
	}
}

func TestFrameChangeGateDeduplicatesStaticFrames(t *testing.T) {
	makePNG := func(c color.RGBA) []byte {
		im := image.NewRGBA(image.Rect(0, 0, 160, 100))
		for y := 0; y < 100; y++ {
			for x := 0; x < 160; x++ {
				im.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, im)
		return buf.Bytes()
	}

	gate := NewFrameChangeGate(time.Second)
	t0 := time.Date(2026, 12, 18, 16, 0, 0, 0, time.UTC)

	f1 := makePNG(color.RGBA{R: 30, G: 30, B: 30, A: 255})
	jpeg1, send1, _, err := gate.Process(f1, t0)
	if err != nil || !send1 || len(jpeg1) == 0 {
		t.Fatalf("first frame must send: send=%v len=%d err=%v", send1, len(jpeg1), err)
	}

	// Identical frame 1.5s later -> skipped by change gate.
	_, send2, score2, err := gate.Process(f1, t0.Add(1500*time.Millisecond))
	if err != nil || send2 || score2 > 0.1 {
		t.Fatalf("static frame should be skipped: send=%v score=%.2f err=%v", send2, score2, err)
	}

	// Visibly different frame 2s later -> sent!
	f2 := makePNG(color.RGBA{R: 220, G: 220, B: 220, A: 255})
	jpeg3, send3, score3, err := gate.Process(f2, t0.Add(2500*time.Millisecond))
	if err != nil || !send3 || len(jpeg3) == 0 || score3 < 50 {
		t.Fatalf("changed frame must send: send=%v score=%.2f err=%v", send3, score3, err)
	}
}

func TestScrubRedactsAPIKey(t *testing.T) {
	c, _ := NewGeminiDuplexClient(DuplexClientConfig{APIKey: "AIzaSySecret12345"})
	out := c.scrub("failed with key=AIzaSySecret12345 on upstream")
	if strings.Contains(out, "AIzaSySecret12345") {
		t.Fatalf("API key leaked in scrubbed text: %q", out)
	}
}
