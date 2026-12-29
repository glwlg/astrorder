package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/audio"
	"github.com/coder/websocket"
)

func TestParsePairingCodeAndWSURL(t *testing.T) {
	// 1. Custom URL scheme
	su, tok, nm, err := parsePairingCode("astrorder-companion://pair?url=https%3A%2F%2Fhome.example.com%2F&token=sec123&name=%E5%85%AC%E5%8F%B8%E7%AC%94%E8%AE%B0%E6%9C%AC")
	if err != nil || su != "https://home.example.com" || tok != "sec123" || nm != "公司笔记本" {
		t.Fatalf("scheme parse=(%q,%q,%q,%v)", su, tok, nm, err)
	}

	// 2. Base64URL JSON
	rawJSON := `{"server_url":"http://192.168.1.9:30001/","token":"tok-456","name":"办公本"}`
	b64 := base64.RawURLEncoding.EncodeToString([]byte(rawJSON))
	su, tok, nm, err = parsePairingCode(b64)
	if err != nil || su != "http://192.168.1.9:30001" || tok != "tok-456" || nm != "办公本" {
		t.Fatalf("base64 parse=(%q,%q,%q,%v)", su, tok, nm, err)
	}

	// 3. WS URL derivation
	ws, err := buildCompanionWSURL("https://home.example.com/sub/")
	if err != nil || ws != "wss://home.example.com/sub/api/v1/audio/companion/ws" {
		t.Fatalf("ws=%q err=%v", ws, err)
	}
	ws, err = buildCompanionWSURL("192.168.1.9:30001")
	if err != nil || ws != "ws://192.168.1.9:30001/api/v1/audio/companion/ws" {
		t.Fatalf("ws=%q err=%v", ws, err)
	}
}

func TestCompanionAgentDualFallbackAndSetupUI(t *testing.T) {
	var (
		receivedMu     sync.Mutex
		receivedTracks []byte
		receivedBytes  int
		startedAck     audio.CompanionControlMessage
		stoppedAck     audio.CompanionControlMessage
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/audio/companion/ws" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer pair-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()

		ctx := r.Context()
		_, rawHello, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var hello audio.CompanionControlMessage
		if err := json.Unmarshal(rawHello, &hello); err != nil || hello.Type != "hello" {
			return
		}
		welcome, _ := json.Marshal(audio.CompanionControlMessage{Type: "welcome", ID: hello.ID})
		_ = conn.Write(ctx, websocket.MessageText, welcome)

		// Trigger dual capture on the companion.
		startMsg, _ := json.Marshal(audio.CompanionControlMessage{
			Type:       "start_capture",
			CaptureID:  "cap-1",
			CaptureSeq: 7,
			Mode:       "dual",
		})
		_ = conn.Write(ctx, websocket.MessageText, startMsg)

		for {
			mt, data, rErr := conn.Read(ctx)
			if rErr != nil {
				return
			}
			if mt == websocket.MessageBinary {
				track, seq, pcm, ok := audio.DecodeCompanionPCMFrame(data)
				if ok && seq == 7 {
					receivedMu.Lock()
					receivedTracks = append(receivedTracks, track)
					receivedBytes += len(pcm)
					enough := receivedBytes >= 1024
					receivedMu.Unlock()
					if enough {
						stopMsg, _ := json.Marshal(audio.CompanionControlMessage{
							Type:       "stop_capture",
							CaptureID:  "cap-1",
							CaptureSeq: 7,
						})
						_ = conn.Write(ctx, websocket.MessageText, stopMsg)
					}
				}
				continue
			}
			var msg audio.CompanionControlMessage
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			receivedMu.Lock()
			if msg.Type == "capture_started" {
				startedAck = msg
			} else if msg.Type == "capture_stopped" {
				stoppedAck = msg
				receivedMu.Unlock()
				return
			}
			receivedMu.Unlock()
		}
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	agent := NewCompanionAgent(cfgPath, CompanionConfig{
		DeviceID:   "comp-test-1",
		DeviceName: "测试笔记本",
	}, nil)

	// Simulate laptop where loopback works but mic returns an error -> dual gracefully degrades to system.
	agent.captureFn = func(ctx context.Context, loopback bool, onPCM func([]byte)) (<-chan error, error) {
		if !loopback {
			return nil, errors.New("no mic")
		}
		done := make(chan error, 1)
		go func() {
			defer close(done)
			chunk := make([]byte, 512)
			for i := 0; i < 4; i++ {
				select {
				case <-ctx.Done():
					return
				case <-time.After(10 * time.Millisecond):
					onPCM(chunk)
				}
			}
			<-ctx.Done()
		}()
		return done, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.Start(ctx)
	defer agent.Stop()

	setupSrv, err := startSetupServer(agent, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer setupSrv.Close()

	// Configure via setup HTTP API using base64 pairing code.
	pairJSON, _ := json.Marshal(map[string]string{
		"server_url": srv.URL,
		"token":      "pair-token",
		"name":       "公司笔记本",
	})
	body, _ := json.Marshal(map[string]any{
		"pairing_code": base64.RawURLEncoding.EncodeToString(pairJSON),
	})
	resp, err := http.Post(setupSrv.URL()+"/api/config", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/config failed: %v %v", resp, err)
	}
	resp.Body.Close()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		receivedMu.Lock()
		done := stoppedAck.Type == "capture_stopped"
		receivedMu.Unlock()
		if done {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	receivedMu.Lock()
	defer receivedMu.Unlock()
	if startedAck.EffectiveMode != "system" || len(startedAck.Notices) == 0 {
		t.Fatalf("expected dual->system degradation notice, got %+v", startedAck)
	}
	if receivedBytes < 1024 || len(receivedTracks) == 0 || receivedTracks[0] != audio.CompanionTrackSystem {
		t.Fatalf("expected system track PCM bytes, got bytes=%d tracks=%v", receivedBytes, receivedTracks)
	}
	if stoppedAck.Type != "capture_stopped" {
		t.Fatalf("expected capture_stopped ack, got %+v", stoppedAck)
	}
}

func TestCompanionAuthWorksThroughProxyStrippingWebSocketAuthorizationHeader(t *testing.T) {
	const wantTicket = "short-lived-single-use-ticket-64chars-000000000000000000000000"
	gotTicketAuth := make(chan bool, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/ws-ticket":
			if r.Header.Get("Authorization") != "Bearer real-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ticket":"` + wantTicket + `"}`))
		case "/api/v1/audio/companion/ws":
			// Simulate reverse proxy stripping Authorization header on WS Upgrade:
			// only accept ?ticket=... here!
			if r.URL.Query().Get("ticket") != wantTicket {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_, rawHello, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var hello audio.CompanionControlMessage
			if json.Unmarshal(rawHello, &hello) != nil {
				return
			}
			welcome, _ := json.Marshal(audio.CompanionControlMessage{Type: "welcome", ID: hello.ID})
			_ = conn.Write(r.Context(), websocket.MessageText, welcome)
			gotTicketAuth <- true
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	agent := NewCompanionAgent(filepath.Join(t.TempDir(), "config.json"), CompanionConfig{
		DeviceID:   "comp-proxy-test",
		DeviceName: "代理后笔记本",
		ServerURL:  srv.URL,
		Token:      "real-token",
	}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.Start(ctx)
	defer agent.Stop()

	select {
	case <-gotTicketAuth:
	case <-time.After(4 * time.Second):
		t.Fatal("companion failed to authenticate via ws-ticket when proxy strips WS Authorization header")
	}
}
