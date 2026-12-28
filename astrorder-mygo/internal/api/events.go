package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// SubscribeOption customizes SubscribeEvents behavior.
type SubscribeOption func(*subscribeConfig)

type subscribeConfig struct {
	initialCursor int64
	onStatus      func(connected bool, err error)
	ssePath       string // optional: if set, stream via HTTP SSE instead of WS /ws/v1/events
	minBackoff    time.Duration
	maxBackoff    time.Duration
}

// WithInitialCursor starts streaming after the given event cursor (0 starts at live head).
func WithInitialCursor(cursor int64) SubscribeOption {
	return func(cfg *subscribeConfig) {
		cfg.initialCursor = cursor
	}
}

// WithOnStatus registers a callback notified whenever the stream connects or disconnects.
func WithOnStatus(fn func(connected bool, err error)) SubscribeOption {
	return func(cfg *subscribeConfig) {
		cfg.onStatus = fn
	}
}

// WithSSEPath switches SubscribeEvents to consume an HTTP text/event-stream endpoint
// (e.g. "/api/v1/events/stream") instead of the default WebSocket "/ws/v1/events".
func WithSSEPath(pathStr string) SubscribeOption {
	return func(cfg *subscribeConfig) {
		cfg.ssePath = strings.TrimSpace(pathStr)
	}
}

// WithBackoff customizes reconnect backoff bounds.
func WithBackoff(minWait, maxWait time.Duration) SubscribeOption {
	return func(cfg *subscribeConfig) {
		if minWait > 0 {
			cfg.minBackoff = minWait
		}
		if maxWait >= minWait && maxWait > 0 {
			cfg.maxBackoff = maxWait
		}
	}
}

// IssueWSTicket requests a short-lived, single-use WebSocket ticket via POST /api/v1/auth/ws-ticket.
func (c *Client) IssueWSTicket(ctx context.Context) (string, error) {
	var res struct {
		Ticket    string `json:"ticket"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/ws-ticket", nil, &res); err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Ticket), nil
}

// SubscribeEvents maintains a resilient, auto-reconnecting real-time event stream
// against /ws/v1/events (or an SSE path via WithSSEPath) across Desktop and js/wasm.
// Blocks until ctx is cancelled.
func (c *Client) SubscribeEvents(ctx context.Context, handler func(EventEnvelope), opts ...SubscribeOption) {
	cfg := subscribeConfig{
		minBackoff: 500 * time.Millisecond,
		maxBackoff: 5 * time.Second,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	cursor := cfg.initialCursor
	backoff := cfg.minBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		var connectedOnce bool
		var err error
		if cfg.ssePath != "" {
			connectedOnce, err = c.consumeSSEOnce(ctx, cfg.ssePath, &cursor, handler, cfg.onStatus)
		} else {
			connectedOnce, err = c.consumeWSOnce(ctx, &cursor, handler, cfg.onStatus)
		}
		if cfg.onStatus != nil {
			cfg.onStatus(false, err)
		}
		if connectedOnce {
			backoff = cfg.minBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff < cfg.maxBackoff {
				backoff = min(cfg.maxBackoff, backoff*2)
			}
		}
	}
}

func (c *Client) consumeWSOnce(
	ctx context.Context,
	cursor *int64,
	handler func(EventEnvelope),
	onStatus func(bool, error),
) (bool, error) {
	base, tok := c.Endpoint()
	if base == "" {
		base = browserOriginFallback()
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return false, fmt.Errorf("api: invalid backend URL %q for websocket", base)
	}
	if strings.EqualFold(u.Scheme, "https") {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/v1/events"

	after := *cursor
	if after < 0 {
		after = 0
	}
	q := u.Query()
	q.Set("after", fmt.Sprintf("%d", after))

	// Prefer a short-lived single-use WS ticket when available (best for browser WASM too);
	// gracefully fall back to token query param / Authorization header.
	if tok != "" {
		ticketCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		ticket, tErr := c.IssueWSTicket(ticketCtx)
		cancel()
		if tErr == nil && ticket != "" {
			q.Set("ticket", ticket)
		} else {
			q.Set("token", tok)
		}
	}
	u.RawQuery = q.Encode()

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, u.String(), wsDialOptions(base, tok))
	cancel()
	if err != nil {
		return false, err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	if onStatus != nil {
		onStatus(true, nil)
	}

	for {
		mt, raw, err := conn.Read(ctx)
		if err != nil {
			return true, err
		}
		if mt != websocket.MessageText || len(raw) == 0 {
			continue
		}
		var env EventEnvelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		if env.Cursor > *cursor {
			*cursor = env.Cursor
		}
		if env.Type == "" || env.Type == "event.cursor" {
			continue
		}
		if handler != nil {
			handler(env)
		}
	}
}

func (c *Client) consumeSSEOnce(
	ctx context.Context,
	ssePath string,
	cursor *int64,
	handler func(EventEnvelope),
	onStatus func(bool, error),
) (bool, error) {
	base, tok := c.Endpoint()
	if base == "" && !allowRelativeBaseURL {
		return false, fmt.Errorf("api: backend URL not configured")
	}
	if !strings.HasPrefix(ssePath, "/") {
		ssePath = "/" + ssePath
	}
	sep := "?"
	if strings.Contains(ssePath, "?") {
		sep = "&"
	}
	target := base + ssePath
	if *cursor > 0 {
		target += fmt.Sprintf("%safter=%d", sep, *cursor)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if origin := c.originFor(base); origin != "" {
		req.Header.Set("Origin", origin)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	// Clone HTTP client with Timeout=0 so long-lived SSE never times out mid-stream.
	sseClient := *c.http
	sseClient.Timeout = 0
	resp, err := sseClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return false, &APIError{Status: resp.StatusCode, Detail: resp.Status}
	}
	if onStatus != nil {
		onStatus(true, nil)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)

	var eventType string
	var dataLines []string
	flush := func() {
		if len(dataLines) == 0 {
			eventType = ""
			return
		}
		raw := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		var env EventEnvelope
		if json.Unmarshal([]byte(raw), &env) == nil {
			if env.Type == "" {
				env.Type = eventType
			}
			if env.Cursor > *cursor {
				*cursor = env.Cursor
			}
			if env.Type != "" && handler != nil {
				handler(env)
			}
		}
		eventType = ""
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	flush()
	return true, scanner.Err()
}
