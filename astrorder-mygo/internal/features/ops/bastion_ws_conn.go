package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"astrorder.dev/mygo/internal/api"
)

const (
	bastionWSMaxTailBytes   = 64 * 1024
	bastionWSMaxWriteChunk  = 64 * 1024
	bastionWSReadLimitBytes = 4 << 20
	bastionWSDialTimeout    = 10 * time.Second
	bastionWSWriteTimeout   = 10 * time.Second
	bastionWSTicketTimeout  = 4 * time.Second
)

type bastionWSOptions struct {
	OnStatus func(connected bool, err error)
	OnOutput func(chunk []byte)
}

// bastionWSConn bridges a full-duplex Bastion SSH WebSocket stream
// (/ws/v1/bastion-ssh/sessions/<sessionID>) to an io.ReadWriteCloser with
// Resize(cols, rows int) error for github.com/egoist/mygo/plugins/terminal.
type bastionWSConn struct {
	client    *api.Client
	sessionID string
	opts      bastionWSOptions

	ctx    context.Context
	cancel context.CancelFunc
	ready  chan struct{}

	mu        sync.Mutex
	conn      *websocket.Conn
	connected bool
	closed    bool
	dialErr   error
	lastErr   error

	readMu  sync.Mutex
	pending []byte

	writeMu sync.Mutex

	tailMu  sync.Mutex
	tailBuf []byte
}

var (
	_ io.ReadWriteCloser = (*bastionWSConn)(nil)
	_ interface {
		Resize(cols, rows int) error
	} = (*bastionWSConn)(nil)
)

// newBastionWSConn starts dialing the Bastion SSH WebSocket in the background
// without blocking the caller (safe to construct from UI / startup goroutines).
func newBastionWSConn(client *api.Client, sessionID string, opts bastionWSOptions) *bastionWSConn {
	ctx, cancel := context.WithCancel(context.Background())
	c := &bastionWSConn{
		client:    client,
		sessionID: strings.TrimSpace(sessionID),
		opts:      opts,
		ctx:       ctx,
		cancel:    cancel,
		ready:     make(chan struct{}),
	}
	go c.connect()
	return c
}

func (c *bastionWSConn) connect() {
	conn, err := c.dial()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		if conn != nil {
			_ = conn.CloseNow()
		}
		close(c.ready)
		return
	}
	if err != nil {
		c.dialErr = err
		c.lastErr = err
		c.mu.Unlock()
		close(c.ready)
		c.notifyStatus(false, err)
		return
	}
	c.conn = conn
	c.connected = true
	c.lastErr = nil
	c.mu.Unlock()

	close(c.ready)
	c.notifyStatus(true, nil)
}

func (c *bastionWSConn) dial() (*websocket.Conn, error) {
	if c.client == nil {
		return nil, errors.New("bastion ws: api client not configured")
	}
	if c.sessionID == "" {
		return nil, errors.New("bastion ws: empty session id")
	}

	base, tok := c.client.Endpoint()
	if base == "" {
		base = bastionWSOriginFallback()
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bastion ws: invalid backend URL %q", base)
	}
	origin := u.Scheme + "://" + u.Host
	if strings.EqualFold(u.Scheme, "https") {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}

	basePath := strings.TrimRight(u.Path, "/")
	u.Path = basePath + "/ws/v1/bastion-ssh/sessions/" + c.sessionID
	u.RawPath = basePath + "/ws/v1/bastion-ssh/sessions/" + url.PathEscape(c.sessionID)

	q := u.Query()
	ticketCtx, ticketCancel := context.WithTimeout(c.ctx, bastionWSTicketTimeout)
	ticket, tErr := c.client.IssueWSTicket(ticketCtx)
	ticketCancel()
	if tErr == nil && ticket != "" {
		q.Set("ticket", ticket)
	} else if tok != "" {
		q.Set("token", tok)
	}
	u.RawQuery = q.Encode()

	dialCtx, dialCancel := context.WithTimeout(c.ctx, bastionWSDialTimeout)
	conn, _, err := websocket.Dial(dialCtx, u.String(), bastionWSDialOptions(origin, tok))
	dialCancel()
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(bastionWSReadLimitBytes)
	return conn, nil
}

func (c *bastionWSConn) waitConn() (*websocket.Conn, error) {
	select {
	case <-c.ready:
	case <-c.ctx.Done():
		return nil, io.ErrClosedPipe
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, io.ErrClosedPipe
	}
	if c.dialErr != nil {
		return nil, c.dialErr
	}
	if c.conn == nil {
		return nil, io.ErrClosedPipe
	}
	return c.conn, nil
}

// Read streams incoming Bastion WebSocket frames (binary or text) into p,
// buffering any partial frame cleanly across subsequent Read calls.
func (c *bastionWSConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	c.readMu.Lock()
	defer c.readMu.Unlock()

	if len(c.pending) > 0 {
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		if len(c.pending) == 0 {
			c.pending = nil
		}
		return n, nil
	}

	conn, err := c.waitConn()
	if err != nil {
		if errors.Is(err, io.ErrClosedPipe) {
			return 0, io.EOF
		}
		return 0, err
	}

	for {
		mt, data, readErr := conn.Read(c.ctx)
		if readErr != nil {
			c.markDisconnected(readErr)
			if c.isClosed() || isNormalWSClose(readErr) {
				return 0, io.EOF
			}
			return 0, readErr
		}
		if (mt != websocket.MessageBinary && mt != websocket.MessageText) || len(data) == 0 {
			continue
		}

		c.appendTail(data)
		if c.opts.OnOutput != nil {
			c.opts.OnOutput(append([]byte(nil), data...))
		}

		n := copy(p, data)
		if n < len(data) {
			c.pending = append([]byte(nil), data[n:]...)
		}
		return n, nil
	}
}

// Write sends raw terminal input bytes as websocket.MessageBinary so literal
// '{' characters never collide with ServeWS's JSON control frame parser.
func (c *bastionWSConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	conn, err := c.waitConn()
	if err != nil {
		return 0, err
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	written := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > bastionWSMaxWriteChunk {
			chunk = p[:bastionWSMaxWriteChunk]
		}
		writeCtx, cancel := context.WithTimeout(c.ctx, bastionWSWriteTimeout)
		wErr := conn.Write(writeCtx, websocket.MessageBinary, chunk)
		cancel()
		if wErr != nil {
			return written, wErr
		}
		written += len(chunk)
		p = p[len(chunk):]
	}
	return written, nil
}

// Resize sends a JSON resize control frame over websocket.MessageText.
// github.com/egoist/mygo/plugins/terminal invokes this automatically on layout changes.
func (c *bastionWSConn) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	payload, err := json.Marshal(struct {
		Type string `json:"type"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}{
		Type: "resize",
		Cols: cols,
		Rows: rows,
	})
	if err != nil {
		return err
	}
	return c.writeControlText(payload)
}

// Interrupt sends a JSON interrupt control frame (Ctrl+C) over websocket.MessageText.
func (c *bastionWSConn) Interrupt() error {
	return c.writeControlText([]byte(`{"type":"interrupt"}`))
}

func (c *bastionWSConn) writeControlText(payload []byte) error {
	conn, err := c.waitConn()
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	writeCtx, cancel := context.WithTimeout(c.ctx, bastionWSWriteTimeout)
	defer cancel()
	return conn.Write(writeCtx, websocket.MessageText, payload)
}

// Close idempotently cancels the connection context and closes the WebSocket.
func (c *bastionWSConn) Close() error {
	var conn *websocket.Conn
	var wasConnected bool

	c.mu.Lock()
	if !c.closed {
		c.closed = true
		conn = c.conn
		wasConnected = c.connected
		c.connected = false
	}
	c.mu.Unlock()

	c.cancel()

	if conn != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "client closed")
		_ = conn.CloseNow()
	}
	if wasConnected {
		c.notifyStatus(false, nil)
	}
	return nil
}

// IsConnected reports whether the underlying WebSocket is currently open.
func (c *bastionWSConn) IsConnected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected && !c.closed
}

// Err returns the last dial or read error, if any.
func (c *bastionWSConn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// Tail returns the bounded recent output captured from incoming WS frames.
func (c *bastionWSConn) Tail() string {
	c.tailMu.Lock()
	defer c.tailMu.Unlock()
	return string(c.tailBuf)
}

func (c *bastionWSConn) appendTail(data []byte) {
	c.tailMu.Lock()
	defer c.tailMu.Unlock()
	c.tailBuf = append(c.tailBuf, data...)
	if len(c.tailBuf) > bastionWSMaxTailBytes {
		excess := len(c.tailBuf) - bastionWSMaxTailBytes
		trimmed := make([]byte, bastionWSMaxTailBytes)
		copy(trimmed, c.tailBuf[excess:])
		c.tailBuf = trimmed
	}
}

func (c *bastionWSConn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *bastionWSConn) markDisconnected(err error) {
	c.mu.Lock()
	wasConnected := c.connected
	closed := c.closed
	c.connected = false
	normal := isNormalWSClose(err)
	if !closed && err != nil && !normal {
		c.lastErr = err
	}
	c.mu.Unlock()

	if wasConnected && !closed {
		notifyErr := err
		if normal {
			notifyErr = nil
		}
		c.notifyStatus(false, notifyErr)
	}
}

func (c *bastionWSConn) notifyStatus(connected bool, err error) {
	if c.opts.OnStatus != nil {
		c.opts.OnStatus(connected, err)
	}
}

func isNormalWSClose(err error) bool {
	if err == nil {
		return false
	}
	status := websocket.CloseStatus(err)
	return status == websocket.StatusNormalClosure || status == websocket.StatusGoingAway
}
