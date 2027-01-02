package websentinel

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	wsBridgeReadLimit     = 16 << 20 // 16 MiB for verification screenshots
	wsHandshakeTimeout    = 5 * time.Second
	wsWriteTimeout        = 10 * time.Second
	wsDefaultReadTimeout  = 45 * time.Second
	wsDefaultPingInterval = 20 * time.Second
	wsDefaultPingTimeout  = 10 * time.Second
	wsCloseUnauthorized   = websocket.StatusCode(4401)
)

type wsBridgeClient struct {
	conn        *websocket.Conn
	sendMu      sync.Mutex
	connectedAt time.Time
	lastSeen    time.Time // protected by Service.mu
	seq         uint64
	version     string
}

func (s *Service) wsTimeoutsLocked() (readTimeout, pingInterval, pingTimeout time.Duration) {
	readTimeout = s.wsReadTimeout
	if readTimeout <= 0 {
		readTimeout = wsDefaultReadTimeout
	}
	pingInterval = s.wsPingInterval
	if pingInterval <= 0 {
		pingInterval = wsDefaultPingInterval
	}
	pingTimeout = s.wsPingTimeout
	if pingTimeout <= 0 {
		pingTimeout = wsDefaultPingTimeout
	}
	return readTimeout, pingInterval, pingTimeout
}

func (s *Service) isWSClientFreshLocked(c *wsBridgeClient, now time.Time) bool {
	if c == nil {
		return false
	}
	readTimeout, _, _ := s.wsTimeoutsLocked()
	last := c.lastSeen
	if last.IsZero() {
		last = c.connectedAt
	}
	if last.IsZero() {
		return false
	}
	return now.Sub(last) <= readTimeout
}

func (s *Service) pruneStaleWSClientsLocked(now time.Time) []*wsBridgeClient {
	if len(s.wsClients) == 0 {
		return nil
	}
	var stale []*wsBridgeClient
	for c := range s.wsClients {
		if !s.isWSClientFreshLocked(c, now) {
			delete(s.wsClients, c)
			stale = append(stale, c)
		}
	}
	if len(stale) > 0 && len(s.wsClients) == 0 {
		s.lastWSDisconnected = now
	}
	return stale
}

func closeStaleWSClients(clients []*wsBridgeClient) {
	for _, c := range clients {
		if c != nil && c.conn != nil {
			_ = c.conn.CloseNow()
		}
	}
}

func (s *Service) evictWSClient(client *wsBridgeClient) {
	if client == nil {
		return
	}
	s.mu.Lock()
	if _, ok := s.wsClients[client]; ok {
		delete(s.wsClients, client)
		if len(s.wsClients) == 0 {
			s.lastWSDisconnected = time.Now()
		}
	}
	s.mu.Unlock()
	if client.conn != nil {
		_ = client.conn.CloseNow()
	}
}

func (c *wsBridgeClient) sendJSON(ctx context.Context, payload any) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return c.sendJSONLocked(ctx, payload)
}

func (c *wsBridgeClient) sendJSONLocked(ctx context.Context, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	return c.conn.Write(writeCtx, websocket.MessageText, raw)
}

type wsClientFrame struct {
	Type string `json:"type"`

	// hello / ping
	Token   string              `json:"token,omitempty"`
	Version string              `json:"version,omitempty"`
	Tabs    []BrowserTabSummary `json:"tabs"`

	// catalog
	Rules []WatchRuleCatalogEntry `json:"rules,omitempty"`

	// command_progress / command_result
	CommandID string         `json:"command_id,omitempty"`
	Step      string         `json:"step,omitempty"`
	Message   string         `json:"message,omitempty"`
	OK        bool           `json:"ok,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	Error     string         `json:"error,omitempty"`
	DoneAt    string         `json:"done_at,omitempty"`
}

func (s *Service) closeAllWSClients(code websocket.StatusCode, reason string) {
	s.mu.Lock()
	if len(s.wsClients) == 0 {
		s.mu.Unlock()
		return
	}
	clients := make([]*wsBridgeClient, 0, len(s.wsClients))
	for c := range s.wsClients {
		clients = append(clients, c)
	}
	s.mu.Unlock()

	for _, c := range clients {
		_ = c.conn.Close(code, reason)
	}
}

func (s *Service) requeuePendingIfWaiting(cmds []RemoteCommand) {
	if len(cmds) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, cmd := range cmds {
		if s.cmdWaiters[cmd.ID] == nil {
			continue
		}
		if cmd.ExpiresAt != "" {
			if exp, err := time.Parse(time.RFC3339, cmd.ExpiresAt); err == nil && now.After(exp) {
				continue
			}
		}
		s.enqueuePendingLocked(cmd)
	}
}

// serveBridgeWS upgrades GET /api/v1/web-sentinel/bridge/ws into a persistent full-duplex
// bridge for the Chrome/Edge extension with instant online/offline detection, sub-5ms command
// dispatch, and real-time command_progress streaming.
func (s *Service) serveBridgeWS(w http.ResponseWriter, r *http.Request) {
	headerToken := extractBridgeToken(r)
	preAuth := headerToken != "" && s.VerifyToken(headerToken)

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Extension origin has already been strictly validated by isAllowedExtensionOrigin(origin) in ServeBridge.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(wsBridgeReadLimit)

	ctx := r.Context()
	var (
		initialVersion string
		initialTabs    []BrowserTabSummary
	)

	if !preAuth {
		hsCtx, hsCancel := context.WithTimeout(ctx, wsHandshakeTimeout)
		_, raw, readErr := conn.Read(hsCtx)
		hsCancel()
		if readErr != nil {
			_ = conn.Close(wsCloseUnauthorized, "unauthorized")
			return
		}
		var hello wsClientFrame
		if err := json.Unmarshal(raw, &hello); err != nil ||
			!strings.EqualFold(strings.TrimSpace(hello.Type), "hello") ||
			!s.VerifyToken(hello.Token) {
			_ = conn.Close(wsCloseUnauthorized, "unauthorized")
			return
		}
		initialVersion = strings.TrimSpace(hello.Version)
		initialTabs = hello.Tabs
	}

	client := &wsBridgeClient{
		conn:    conn,
		version: initialVersion,
	}

	// Hold client.sendMu across registration and the initial "welcome" write so:
	// 1. ExtensionStatus() is immediately online the moment the peer receives "welcome", and
	// 2. "welcome" is strictly the first frame on the wire ahead of any concurrent command push.
	// Lock order is strictly client.sendMu -> s.mu (never inverted).
	client.sendMu.Lock()

	now := time.Now()
	s.mu.Lock()
	s.wsSeq++
	client.connectedAt = now
	client.lastSeen = now
	client.seq = s.wsSeq
	readTimeout, pingInterval, pingTimeout := s.wsTimeoutsLocked()
	if s.wsClients == nil {
		s.wsClients = map[*wsBridgeClient]struct{}{}
	}
	s.wsClients[client] = struct{}{}
	s.lastExtensionSeen = now
	s.lastWSDisconnected = time.Time{}
	if initialTabs != nil {
		s.extensionTabs = append([]BrowserTabSummary(nil), initialTabs...)
	}
	pending := s.drainValidPendingLocked(now)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.wsClients, client)
		if len(s.wsClients) == 0 {
			s.lastWSDisconnected = time.Now()
		}
		s.mu.Unlock()
	}()

	welcomeErr := client.sendJSONLocked(ctx, map[string]any{
		"type":        "welcome",
		"ok":          true,
		"server_time": time.Now().UTC().Format(time.RFC3339),
	})
	client.sendMu.Unlock()
	if welcomeErr != nil {
		s.requeuePendingIfWaiting(pending)
		return
	}

	// Immediately flush any queued pending commands over WS.
	for i, cmd := range pending {
		if err := client.sendJSON(ctx, map[string]any{
			"type":    "command",
			"command": cmd,
		}); err != nil {
			s.requeuePendingIfWaiting(pending[i:])
			return
		}
	}

	connCtx, connCancel := context.WithCancel(ctx)
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				pingCtx, pingCancel := context.WithTimeout(connCtx, pingTimeout)
				pingErr := conn.Ping(pingCtx)
				pingCancel()
				if pingErr != nil {
					connCancel()
					_ = conn.CloseNow()
					return
				}
				now := time.Now()
				s.mu.Lock()
				client.lastSeen = now
				s.lastExtensionSeen = now
				s.mu.Unlock()
			}
		}
	}()
	defer func() {
		connCancel()
		_ = conn.CloseNow()
		<-pingDone
	}()

	for {
		readCtx, readCancel := context.WithTimeout(connCtx, readTimeout)
		_, raw, err := conn.Read(readCtx)
		readCancel()
		if err != nil {
			return
		}
		recvAt := time.Now()
		s.mu.Lock()
		client.lastSeen = recvAt
		s.lastExtensionSeen = recvAt
		s.mu.Unlock()
		var frame wsClientFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			continue
		}

		switch strings.ToLower(strings.TrimSpace(frame.Type)) {
		case "hello":
			s.mu.Lock()
			s.lastExtensionSeen = time.Now()
			if v := strings.TrimSpace(frame.Version); v != "" {
				client.version = v
			}
			if frame.Tabs != nil {
				s.extensionTabs = append([]BrowserTabSummary(nil), frame.Tabs...)
			}
			s.mu.Unlock()
			if err := client.sendJSON(ctx, map[string]any{
				"type":        "welcome",
				"ok":          true,
				"server_time": time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				return
			}

		case "ping":
			s.mu.Lock()
			s.lastExtensionSeen = time.Now()
			if frame.Tabs != nil {
				s.extensionTabs = append([]BrowserTabSummary(nil), frame.Tabs...)
			}
			s.mu.Unlock()
			if err := client.sendJSON(ctx, map[string]any{
				"type":        "pong",
				"server_time": time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				return
			}

		case "catalog":
			s.mu.Lock()
			s.lastExtensionSeen = time.Now()
			s.mu.Unlock()
			if err := s.SaveRuleCatalog(ctx, frame.Rules); err != nil {
				if sendErr := client.sendJSON(ctx, map[string]any{
					"type":  "catalog_ack",
					"ok":    false,
					"error": err.Error(),
				}); sendErr != nil {
					return
				}
				continue
			}
			saved := s.ListRuleCatalog(ctx)
			if err := client.sendJSON(ctx, map[string]any{
				"type":       "catalog_ack",
				"ok":         true,
				"count":      len(saved),
				"updated_at": s.catalogLastUpdatedAt(),
			}); err != nil {
				return
			}

		case "command_progress":
			cmdID := strings.TrimSpace(frame.CommandID)
			var meta map[string]string
			s.mu.Lock()
			s.lastExtensionSeen = time.Now()
			if cmdID != "" {
				if waiter := s.cmdWaiters[cmdID]; waiter != nil && len(waiter.meta) > 0 {
					meta = make(map[string]string, len(waiter.meta))
					for k, v := range waiter.meta {
						meta[k] = v
					}
				}
			}
			s.mu.Unlock()
			if cmdID != "" && s.options.EventPub != nil {
				_ = s.options.EventPub.Publish(ctx, "web_sentinel.command_progress", map[string]any{
					"command_id": cmdID,
					"ticket_id":  meta["ticket_id"],
					"item_id":    meta["item_id"],
					"rule_id":    meta["rule_id"],
					"step":       strings.TrimSpace(frame.Step),
					"message":    strings.TrimSpace(frame.Message),
					"timestamp":  time.Now().UTC().Format(time.RFC3339),
				})
			}

		case "command_result":
			s.mu.Lock()
			s.lastExtensionSeen = time.Now()
			s.mu.Unlock()
			_ = s.CompleteRemoteCommand(RemoteCommandResult{
				CommandID: frame.CommandID,
				OK:        frame.OK,
				Data:      frame.Data,
				Error:     frame.Error,
				DoneAt:    frame.DoneAt,
			})
		}
	}
}
