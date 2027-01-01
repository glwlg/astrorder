package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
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
	pingInterval  time.Duration
	pingTimeout   time.Duration
	wakeCh        <-chan struct{}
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

// WithPingInterval customizes the WebSocket application-level Ping liveness
// heartbeat (native builds only; ignored on js/wasm). Pass interval <= 0 to disable.
func WithPingInterval(interval, timeout time.Duration) SubscribeOption {
	return func(cfg *subscribeConfig) {
		cfg.pingInterval = interval
		if timeout > 0 {
			cfg.pingTimeout = timeout
		}
	}
}

// WithWake supplies a trigger channel that immediately tears down any active
// or sleeping socket and redials without backoff (e.g. on iOS foreground resume).
func WithWake(ch <-chan struct{}) SubscribeOption {
	return func(cfg *subscribeConfig) {
		cfg.wakeCh = ch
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
	defaultPing := 15 * time.Second
	if runtime.GOOS == "js" {
		defaultPing = 0
	}
	cfg := subscribeConfig{
		minBackoff:   500 * time.Millisecond,
		maxBackoff:   5 * time.Second,
		pingInterval: defaultPing,
		pingTimeout:  6 * time.Second,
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
		var woke bool
		var err error
		if cfg.ssePath != "" {
			connectedOnce, err = c.consumeSSEOnce(ctx, cfg.ssePath, &cursor, handler, cfg.onStatus)
		} else {
			connectedOnce, woke, err = c.consumeWSOnce(ctx, &cursor, handler, cfg.onStatus, cfg.pingInterval, cfg.pingTimeout, cfg.wakeCh)
		}
		if cfg.onStatus != nil {
			cfg.onStatus(false, err)
		}
		if woke {
			backoff = cfg.minBackoff
			c.CloseIdleConnections()
			continue
		}
		if connectedOnce {
			backoff = cfg.minBackoff
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-cfg.wakeCh:
			timer.Stop()
			backoff = cfg.minBackoff
			c.CloseIdleConnections()
		case <-timer.C:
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
	pingInterval time.Duration,
	pingTimeout time.Duration,
	wakeCh <-chan struct{},
) (bool, bool, error) {
	base, tok := c.Endpoint()
	if base == "" {
		base = browserOriginFallback()
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return false, false, fmt.Errorf("api: invalid backend URL %q for websocket", base)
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
		return false, false, err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	if onStatus != nil {
		onStatus(true, nil)
	}

	wsCtx, wsCancel := context.WithCancel(ctx)
	defer wsCancel()

	var woken atomic.Bool
	if runtime.GOOS == "js" {
		pingInterval = 0
	}
	if pingInterval > 0 || wakeCh != nil {
		go func() {
			var ticker *time.Ticker
			var tickCh <-chan time.Time
			if pingInterval > 0 {
				ticker = time.NewTicker(pingInterval)
				defer ticker.Stop()
				tickCh = ticker.C
			}
			for {
				select {
				case <-wsCtx.Done():
					return
				case <-wakeCh:
					woken.Store(true)
					wsCancel()
					_ = conn.CloseNow()
					return
				case <-tickCh:
					pTimeout := pingTimeout
					if pTimeout <= 0 {
						pTimeout = 6 * time.Second
					}
					pCtx, pCancel := context.WithTimeout(wsCtx, pTimeout)
					pingErr := conn.Ping(pCtx)
					pCancel()
					if pingErr != nil {
						wsCancel()
						_ = conn.CloseNow()
						return
					}
				}
			}
		}()
	}

	for {
		mt, raw, err := conn.Read(wsCtx)
		if err != nil {
			return true, woken.Load(), err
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
