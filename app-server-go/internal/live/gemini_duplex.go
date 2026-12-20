// Package live implements Astrorder's full-duplex real-time audio-visual voice client
// for Google's Gemini Live Duplex 1 (`gemini-live-duplex-1`) and Gemini Live 1 (`gemini-live-1`)
// over the Live Interactions WebSocket API (`/v1beta/interactions/live`).
package live

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	DefaultModel        = "gemini-live-duplex-1"
	DefaultVoice        = "Fola"
	DefaultThinking     = "medium"
	DefaultBaseURL      = "https://generativelanguage.googleapis.com/v1beta"
	InputSampleRate     = 16000
	OutputSampleRate    = 24000
	keepaliveInterval   = 100 * time.Millisecond
	keepaliveChunkBytes = (InputSampleRate * 100 / 1000) * 2 // 3200 bytes zero PCM16
	wsMaxReadBytes      = 16 << 20
)

// ToolSpec defines one function tool declared to Gemini Live Interactions API.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// DuplexEvent is a normalized event emitted from an upstream Gemini Live Interactions session.
type DuplexEvent struct {
	Kind       string         // audio_out | barge_in | activity | transcript_in | transcript_out | turn_complete | tool_call | usage | reconnected | error | closed
	Audio      []byte         // raw 24kHz mono PCM16 bytes when Kind == "audio_out"
	Active     bool           // user speaking activity when Kind == "activity"
	Text       string         // transcript delta/final or error detail
	Final      bool           // true on final user transcript
	CallID     string         // tool call ID
	ToolName   string         // tool function name
	ToolArgs   map[string]any // parsed tool arguments
	Usage      map[string]any // optional cumulative usage
}

// DuplexClientConfig configures one Gemini Live Interactions WebSocket session.
type DuplexClientConfig struct {
	APIKey            string
	BaseURL           string
	Model             string
	Voice             string
	ThinkingLevel     string
	GoogleSearch      bool
	SystemInstruction string
	Tools             []ToolSpec
	HTTPClient        *http.Client
	KeepaliveInterval time.Duration // defaults to 100ms
}

// BuildLiveInteractionsURL derives the WebSocket endpoint `wss://<host>/<version>/interactions/live`.
func BuildLiveInteractionsURL(rawBase string) string {
	base := strings.TrimRight(strings.TrimSpace(rawBase), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	if (strings.HasPrefix(base, "ws://") || strings.HasPrefix(base, "wss://")) && strings.HasSuffix(base, "/interactions/live") {
		return base
	}
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "wss://generativelanguage.googleapis.com/v1beta/interactions/live"
	}
	scheme := "wss"
	if u.Scheme == "http" || u.Scheme == "ws" {
		scheme = "ws"
	}
	version := "v1beta"
	for _, seg := range strings.Split(strings.Trim(u.Path, "/"), "/") {
		if strings.HasPrefix(seg, "v") && len(seg) >= 2 {
			version = seg
			break
		}
	}
	return fmt.Sprintf("%s://%s/%s/interactions/live", scheme, u.Host, version)
}

// BuildCreateEvent constructs the exact `interaction.create` payload for Gemini Live Interactions API.
func BuildCreateEvent(cfg DuplexClientConfig) map[string]any {
	model := strings.TrimPrefix(strings.TrimSpace(cfg.Model), "models/")
	if model == "" {
		model = DefaultModel
	}
	gen := map[string]any{
		"audio_config": map[string]any{
			"input_stream": fmt.Sprintf("audio/pcm;rate=%d", InputSampleRate),
		},
	}
	if tl := strings.ToLower(strings.TrimSpace(cfg.ThinkingLevel)); tl == "low" || tl == "medium" || tl == "high" {
		gen["thinking_level"] = tl
	}
	if voice := strings.TrimSpace(cfg.Voice); voice != "" {
		gen["speech_config"] = []map[string]any{{"voice": voice}}
	}
	ev := map[string]any{
		"event_type":        "interaction.create",
		"model":             model,
		"store":             false, // Required by Live Interactions API
		"generation_config": gen,
	}
	if sys := strings.TrimSpace(cfg.SystemInstruction); sys != "" {
		ev["system_instruction"] = sys
	}
	tools := make([]map[string]any, 0, len(cfg.Tools)+1)
	for _, t := range cfg.Tools {
		tools = append(tools, map[string]any{
			"type":        "function",
			"name":        t.Name,
			"description": t.Description,
			"parameters":  t.Parameters,
		})
	}
	if cfg.GoogleSearch {
		tools = append(tools, map[string]any{"type": "google_search"})
	}
	if len(tools) > 0 {
		ev["tools"] = tools
	}
	return ev
}

// GeminiDuplexClient manages a single live full-duplex WebSocket connection to Gemini Live Interactions API.
type GeminiDuplexClient struct {
	cfg    DuplexClientConfig
	wsURL  string
	model  string
	isFull bool // true for gemini-live-duplex-*; false for turn-based gemini-live-1

	connMu        sync.Mutex
	ws            *websocket.Conn
	interactionID string
	closed        atomic.Bool
	lastAudioNano atomic.Int64

	pendingMu sync.Mutex
	pending   []map[string]any

	keepaliveStop chan struct{}
	keepaliveDone chan struct{}
	closeOnce     sync.Once

	saidMu    sync.Mutex
	saidByTID map[string]string
	srcByTID  map[string]string
}

// NewGeminiDuplexClient creates a client ready to Connect().
func NewGeminiDuplexClient(cfg DuplexClientConfig) (*GeminiDuplexClient, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("未配置 Gemini API Key（请在识海语音设置或模型与服务中配置 Gemini Key）")
	}
	model := strings.TrimPrefix(strings.TrimSpace(cfg.Model), "models/")
	if model == "" {
		model = DefaultModel
	}
	if cfg.KeepaliveInterval <= 0 {
		cfg.KeepaliveInterval = keepaliveInterval
	}
	isTextTurnModel := strings.HasPrefix(strings.ToLower(model), "gemini-live-1")
	return &GeminiDuplexClient{
		cfg:       cfg,
		wsURL:     BuildLiveInteractionsURL(cfg.BaseURL),
		model:     model,
		isFull:    !isTextTurnModel,
		saidByTID: make(map[string]string),
		srcByTID:  make(map[string]string),
	}, nil
}

// IsFullDuplex reports whether the selected model is full-duplex (gemini-live-duplex-1).
func (c *GeminiDuplexClient) IsFullDuplex() bool { return c.isFull }

// InteractionID returns the server-assigned live interaction ID after Connect.
func (c *GeminiDuplexClient) InteractionID() string {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	return c.interactionID
}

// Connect establishes the WebSocket, sends `interaction.create`, waits for `interaction.created`,
// and starts the mandatory 100ms zero-PCM keepalive stream.
func (c *GeminiDuplexClient) Connect(ctx context.Context) error {
	if err := c.dialAndAttach(ctx, false); err != nil {
		return err
	}
	c.keepaliveStop = make(chan struct{})
	c.keepaliveDone = make(chan struct{})
	go c.keepaliveLoop()
	return nil
}

func (c *GeminiDuplexClient) dialAndAttach(ctx context.Context, reconnect bool) error {
	dialCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	httpClient := c.cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: &http.Transport{Proxy: http.ProxyFromEnvironment},
		}
	}
	conn, _, err := websocket.Dial(dialCtx, c.wsURL, &websocket.DialOptions{
		HTTPClient: httpClient,
		HTTPHeader: http.Header{
			"x-goog-api-key": {strings.TrimSpace(c.cfg.APIKey)},
		},
	})
	if err != nil {
		return fmt.Errorf("连接 Gemini Live 失败：%s", c.scrub(err.Error()))
	}
	conn.SetReadLimit(wsMaxReadBytes)

	var handshake map[string]any
	if reconnect {
		c.connMu.Lock()
		id := c.interactionID
		c.connMu.Unlock()
		handshake = map[string]any{
			"event_type": "interaction.connect",
			"id":         id,
		}
	} else {
		handshake = BuildCreateEvent(c.cfg)
	}

	rawHS, err := json.Marshal(handshake)
	if err != nil {
		_ = conn.CloseNow()
		return err
	}
	if err := conn.Write(dialCtx, websocket.MessageText, rawHS); err != nil {
		_ = conn.CloseNow()
		return fmt.Errorf("发送 Gemini Live 握手失败：%s", c.scrub(err.Error()))
	}

	// Wait for interaction.created / interaction.connected
	for {
		_, data, err := conn.Read(dialCtx)
		if err != nil {
			_ = conn.CloseNow()
			return fmt.Errorf("等待 Gemini Live 就绪失败：%s", c.scrub(err.Error()))
		}
		events := decodeWireBatch(data)
		for _, ev := range events {
			kind, _ := ev["event_type"].(string)
			switch kind {
			case "error":
				_ = conn.CloseNow()
				return fmt.Errorf("Gemini Live 初始化拒绝：%s", c.extractErrorText(ev))
			case "interaction.created", "interaction.connected":
				c.connMu.Lock()
				if id, ok := ev["interaction_id"].(string); ok && id != "" {
					c.interactionID = id
				} else if id, ok := ev["id"].(string); ok && id != "" {
					c.interactionID = id
				}
				old := c.ws
				c.ws = conn
				c.connMu.Unlock()
				if old != nil && old != conn {
					_ = old.CloseNow()
				}
				return nil
			default:
				c.pendingMu.Lock()
				c.pending = append(c.pending, ev)
				c.pendingMu.Unlock()
			}
		}
	}
}

func (c *GeminiDuplexClient) writeJSON(ctx context.Context, payload map[string]any) error {
	if c.closed.Load() {
		return errors.New("gemini live session is closed")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	c.connMu.Lock()
	ws := c.ws
	if ws == nil {
		c.connMu.Unlock()
		return errors.New("gemini live websocket disconnected")
	}
	writeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	err = ws.Write(writeCtx, websocket.MessageText, raw)
	cancel()
	c.connMu.Unlock()
	if err != nil {
		return errors.New(c.scrub(err.Error()))
	}
	return nil
}

// keepaliveLoop ensures the 16kHz audio stream NEVER stalls (required by gemini-live-duplex-1;
// pausing audio stalls inference and terminates the session after 60s idle).
func (c *GeminiDuplexClient) keepaliveLoop() {
	defer close(c.keepaliveDone)
	silenceB64 := base64.StdEncoding.EncodeToString(make([]byte, keepaliveChunkBytes))
	ticker := time.NewTicker(c.cfg.KeepaliveInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.keepaliveStop:
			return
		case <-ticker.C:
			if c.closed.Load() {
				return
			}
			last := c.lastAudioNano.Load()
			if last == 0 || time.Since(time.Unix(0, last)) >= c.cfg.KeepaliveInterval {
				_ = c.writeJSON(context.Background(), map[string]any{
					"event_type": "input.audio.append",
					"data":       silenceB64,
				})
			}
		}
	}
}

// SendAudio streams raw 16kHz mono PCM16 bytes to Gemini Live.
func (c *GeminiDuplexClient) SendAudio(ctx context.Context, pcm16 []byte) error {
	if len(pcm16) == 0 || c.closed.Load() {
		return nil
	}
	c.lastAudioNano.Store(time.Now().UnixNano())
	return c.writeJSON(ctx, map[string]any{
		"event_type": "input.audio.append",
		"data":       base64.StdEncoding.EncodeToString(pcm16),
	})
}

// SendVideoFrame streams a JPEG frame (<=1fps, <=1280px) to Gemini Live.
func (c *GeminiDuplexClient) SendVideoFrame(ctx context.Context, jpegBytes []byte) error {
	if len(jpegBytes) == 0 || c.closed.Load() {
		return nil
	}
	return c.writeJSON(ctx, map[string]any{
		"event_type": "input.video.append",
		"mime_type":  "image/jpeg",
		"stream_id":  "screen",
		"data":       base64.StdEncoding.EncodeToString(jpegBytes),
	})
}

// SendText sends a mid-session text input (supported by gemini-live-1; ignored on duplex models).
func (c *GeminiDuplexClient) SendText(ctx context.Context, text string) error {
	if strings.TrimSpace(text) == "" || c.isFull || c.closed.Load() {
		return nil
	}
	return c.writeJSON(ctx, map[string]any{
		"event_type": "input",
		"content": []map[string]any{
			{"type": "text", "text": text},
		},
	})
}

// SendToolResult returns a function call result back to Gemini Live.
func (c *GeminiDuplexClient) SendToolResult(ctx context.Context, callID, name string, result map[string]any, isErr bool) error {
	ev := map[string]any{
		"event_type": "function_result",
		"call_id":    callID,
		"name":       name,
		"result":     result,
	}
	if isErr {
		ev["is_error"] = true
	}
	return c.writeJSON(ctx, ev)
}

// ReadLoop continuously reads events from Gemini Live, auto-reconnecting on server drain
// (`interaction.requires_reconnection`), and delivers normalized DuplexEvents to onEvent.
func (c *GeminiDuplexClient) ReadLoop(ctx context.Context, onEvent func(DuplexEvent)) {
	for {
		if ctx.Err() != nil || c.closed.Load() {
			onEvent(DuplexEvent{Kind: "closed"})
			return
		}

		// Drain any buffered early events first.
		c.pendingMu.Lock()
		var batch []map[string]any
		if len(c.pending) > 0 {
			batch = c.pending
			c.pending = nil
		}
		c.pendingMu.Unlock()

		if len(batch) == 0 {
			c.connMu.Lock()
			ws := c.ws
			c.connMu.Unlock()
			if ws == nil {
				onEvent(DuplexEvent{Kind: "closed"})
				return
			}
			_, raw, err := ws.Read(ctx)
			if err != nil {
				if c.closed.Load() || ctx.Err() != nil {
					onEvent(DuplexEvent{Kind: "closed"})
					return
				}
				// Attempt transparent reconnect to the same interaction if we have an ID.
				if c.InteractionID() != "" && c.dialAndAttach(ctx, true) == nil {
					onEvent(DuplexEvent{Kind: "reconnected"})
					continue
				}
				onEvent(DuplexEvent{Kind: "error", Text: "Gemini Live 连接中断：" + c.scrub(err.Error())})
				onEvent(DuplexEvent{Kind: "closed"})
				return
			}
			batch = decodeWireBatch(raw)
		}

		for _, ev := range batch {
			kind, _ := ev["event_type"].(string)
			if kind == "interaction.requires_reconnection" {
				if c.InteractionID() != "" && c.dialAndAttach(ctx, true) == nil {
					onEvent(DuplexEvent{Kind: "reconnected"})
					continue
				}
				onEvent(DuplexEvent{Kind: "error", Text: "Gemini Live 重连失败"})
				onEvent(DuplexEvent{Kind: "closed"})
				return
			}
			for _, mapped := range c.mapEvent(ev) {
				onEvent(mapped)
				if mapped.Kind == "closed" {
					return
				}
			}
		}
	}
}

func (c *GeminiDuplexClient) mapEvent(ev map[string]any) []DuplexEvent {
	kind, _ := ev["event_type"].(string)
	switch kind {
	case "output.audio.append":
		dataStr, _ := ev["data"].(string)
		if dataStr == "" {
			return nil
		}
		pcm, err := base64.StdEncoding.DecodeString(dataStr)
		if err != nil || len(pcm) == 0 {
			return nil
		}
		return []DuplexEvent{{Kind: "audio_out", Audio: pcm}}

	case "function_call":
		callID := stringField(ev, "call_id", "id")
		name := stringField(ev, "name")
		args := parseToolArgs(ev["arguments"])
		return []DuplexEvent{{Kind: "tool_call", CallID: callID, ToolName: name, ToolArgs: args}}

	case "step.start":
		if step, ok := ev["step"].(map[string]any); ok && stringField(step, "type") == "function_call" {
			return []DuplexEvent{{
				Kind:     "tool_call",
				CallID:   stringField(step, "id", "call_id"),
				ToolName: stringField(step, "name"),
				ToolArgs: parseToolArgs(step["arguments"]),
			}}
		}
		return nil

	case "output.transcript.start":
		tid := stringField(ev, "transcript_id")
		src := stringField(ev, "source")
		c.saidMu.Lock()
		c.srcByTID[tid] = src
		c.saidMu.Unlock()
		if src == "user" {
			events := []DuplexEvent{{Kind: "activity", Active: true}}
			// On gemini-live-duplex-1 there is no separate `output.interrupted` event:
			// user transcript start IS the live barge-in signal!
			if c.isFull {
				events = append([]DuplexEvent{{Kind: "barge_in"}}, events...)
			}
			return events
		}
		return nil

	case "output.transcript.delta":
		if stringField(ev, "transcription_type") == "interim" {
			return nil
		}
		tid := stringField(ev, "transcript_id")
		src := stringField(ev, "source")
		c.saidMu.Lock()
		if src == "" {
			src = c.srcByTID[tid]
		}
		text, _ := ev["text"].(string)
		if text == "" {
			c.saidMu.Unlock()
			return nil
		}
		if src == "user" {
			c.saidByTID[tid] += text
			c.saidMu.Unlock()
			return []DuplexEvent{{Kind: "transcript_in", Text: text}}
		}
		c.saidMu.Unlock()
		return []DuplexEvent{{Kind: "transcript_out", Text: text}}

	case "output.transcript.stop":
		tid := stringField(ev, "transcript_id")
		c.saidMu.Lock()
		src := c.srcByTID[tid]
		delete(c.srcByTID, tid)
		if src == "" {
			src = stringField(ev, "source")
		}
		said := c.saidByTID[tid]
		delete(c.saidByTID, tid)
		c.saidMu.Unlock()

		if src == "user" {
			out := make([]DuplexEvent, 0, 2)
			if strings.TrimSpace(said) != "" {
				out = append(out, DuplexEvent{Kind: "transcript_in", Text: said, Final: true})
			}
			out = append(out, DuplexEvent{Kind: "activity", Active: false})
			return out
		}
		return []DuplexEvent{{Kind: "turn_complete"}}

	case "output.interrupted":
		return []DuplexEvent{{Kind: "barge_in"}}

	case "interaction.status_update":
		if u, ok := ev["usage"].(map[string]any); ok {
			return []DuplexEvent{{Kind: "usage", Usage: u}}
		}
		return nil

	case "interaction.completed":
		var out []DuplexEvent
		if u, ok := ev["usage"].(map[string]any); ok {
			out = append(out, DuplexEvent{Kind: "usage", Usage: u})
		}
		out = append(out, DuplexEvent{Kind: "closed"})
		return out

	case "interaction.cancelled", "interaction.canceled":
		return []DuplexEvent{{Kind: "closed"}}

	case "error":
		return []DuplexEvent{{Kind: "error", Text: c.extractErrorText(ev)}}
	}
	return nil
}

// Close gracefully ends the live interaction (`interaction.complete`) and stops keepalive.
func (c *GeminiDuplexClient) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		if c.keepaliveStop != nil {
			close(c.keepaliveStop)
			<-c.keepaliveDone
		}
		c.connMu.Lock()
		ws := c.ws
		c.ws = nil
		c.connMu.Unlock()
		if ws != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = ws.Write(ctx, websocket.MessageText, []byte(`{"event_type":"interaction.complete"}`))
			_ = ws.Close(websocket.StatusNormalClosure, "bye")
			cancel()
		}
	})
	return nil
}

func (c *GeminiDuplexClient) scrub(s string) string {
	key := strings.TrimSpace(c.cfg.APIKey)
	if key != "" && strings.Contains(s, key) {
		s = strings.ReplaceAll(s, key, "[REDACTED]")
	}
	return s
}

func (c *GeminiDuplexClient) extractErrorText(ev map[string]any) string {
	errObj, _ := ev["error"].(map[string]any)
	code := stringField(errObj, "code")
	msg := stringField(errObj, "message")
	text := strings.TrimSpace(strings.Trim(code+": "+msg, ": "))
	if text == "" {
		text = "unknown upstream error"
	}
	if len(text) > 300 {
		text = text[:300]
	}
	return c.scrub(text)
}

func decodeWireBatch(raw []byte) []map[string]any {
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	if arr, ok := top["events"].([]any); ok {
		out := make([]map[string]any, 0, len(arr))
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return []map[string]any{top}
}

func stringField(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch s := v.(type) {
			case string:
				if strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			case float64:
				return fmt.Sprintf("%.0f", s)
			}
		}
	}
	return ""
}

func parseToolArgs(raw any) map[string]any {
	if raw == nil {
		return map[string]any{}
	}
	switch v := raw.(type) {
	case map[string]any:
		return v
	case string:
		var out map[string]any
		if json.Unmarshal([]byte(v), &out) == nil && out != nil {
			return out
		}
		return map[string]any{"_raw": v}
	default:
		return map[string]any{}
	}
}
