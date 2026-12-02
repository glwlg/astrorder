package websentinel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxCommandQueueLen   = 32
	defaultCommandWait   = 60 * time.Second
	extensionOnlineGrace = 45 * time.Second
)

// BrowserTabSummary describes an open browser tab reported by the connected Chrome extension.
type BrowserTabSummary struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

// RemoteCommand is a browser automation / scraping command dispatched by an Astrorder Agent
// and executed by the connected Chrome extension via the bridge poll channel.
type RemoteCommand struct {
	ID        string         `json:"id"`
	Action    string         `json:"action"` // list_tabs | sniff_page | run_scrape
	Payload   map[string]any `json:"payload,omitempty"`
	CreatedAt string         `json:"created_at"`
}

// RemoteCommandResult is returned by the Chrome extension after executing a RemoteCommand.
type RemoteCommandResult struct {
	CommandID string         `json:"command_id"`
	OK        bool           `json:"ok"`
	Data      map[string]any `json:"data,omitempty"`
	Error     string         `json:"error,omitempty"`
	DoneAt    string         `json:"done_at"`
}

type pendingCommandWaiter struct {
	cmd  RemoteCommand
	done chan RemoteCommandResult
}

func randomCommandID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "wsc_" + hex.EncodeToString(b[:])
}

// RecordExtensionHeartbeat updates online timestamp and latest open tab snapshot reported by the extension.
func (s *Service) RecordExtensionHeartbeat(tabs []BrowserTabSummary) {
	s.mu.Lock()
	s.lastExtensionSeen = time.Now()
	if tabs != nil {
		s.extensionTabs = append([]BrowserTabSummary(nil), tabs...)
	}
	s.mu.Unlock()
}

// ExtensionStatus reports whether a browser extension has polled recently and its known tabs.
func (s *Service) ExtensionStatus() (bool, string, []BrowserTabSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastExtensionSeen.IsZero() {
		return false, "", []BrowserTabSummary{}
	}
	online := time.Since(s.lastExtensionSeen) <= extensionOnlineGrace
	return online, s.lastExtensionSeen.UTC().Format(time.RFC3339), append([]BrowserTabSummary(nil), s.extensionTabs...)
}

// PollCommands claims any queued Agent remote commands for the connected browser extension.
// Supports optional short long-poll (up to 15s) so Agent commands execute within milliseconds!
func (s *Service) PollCommands(ctx context.Context, wait time.Duration) []RemoteCommand {
	s.mu.Lock()
	s.lastExtensionSeen = time.Now()
	if len(s.pendingCmds) > 0 {
		out := append([]RemoteCommand(nil), s.pendingCmds...)
		s.pendingCmds = nil
		s.mu.Unlock()
		return out
	}
	notifyCh := make(chan struct{}, 1)
	s.pollWaiters = append(s.pollWaiters, notifyCh)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		for i, ch := range s.pollWaiters {
			if ch == notifyCh {
				s.pollWaiters = append(s.pollWaiters[:i], s.pollWaiters[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}()

	if wait <= 0 {
		return []RemoteCommand{}
	}
	if wait > 15*time.Second {
		wait = 15 * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return []RemoteCommand{}
	case <-timer.C:
		return []RemoteCommand{}
	case <-notifyCh:
		s.mu.Lock()
		out := append([]RemoteCommand(nil), s.pendingCmds...)
		s.pendingCmds = nil
		s.mu.Unlock()
		return out
	}
}

// DispatchRemoteCommand queues a command for the Chrome extension and waits for its result.
func (s *Service) DispatchRemoteCommand(ctx context.Context, action string, payload map[string]any, timeout time.Duration) (RemoteCommandResult, error) {
	if !s.isEnabled() {
		return RemoteCommandResult{}, ErrDisabled
	}
	if timeout <= 0 {
		timeout = defaultCommandWait
	}
	cmd := RemoteCommand{
		ID:        randomCommandID(),
		Action:    strings.TrimSpace(action),
		Payload:   payload,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	waiter := &pendingCommandWaiter{
		cmd:  cmd,
		done: make(chan RemoteCommandResult, 1),
	}

	s.mu.Lock()
	if s.cmdWaiters == nil {
		s.cmdWaiters = map[string]*pendingCommandWaiter{}
	}
	if len(s.pendingCmds) >= maxCommandQueueLen {
		s.pendingCmds = s.pendingCmds[1:]
	}
	s.pendingCmds = append(s.pendingCmds, cmd)
	s.cmdWaiters[cmd.ID] = waiter
	for _, ch := range s.pollWaiters {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.cmdWaiters, cmd.ID)
		s.mu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res := <-waiter.done:
		return res, nil
	case <-ctx.Done():
		return RemoteCommandResult{}, ctx.Err()
	case <-timer.C:
		return RemoteCommandResult{}, errors.New("等待浏览器插件执行超时（请确认已打开 Chrome/Edge 且星序网页哨兵已配对在线）")
	}
}

// CompleteRemoteCommand delivers an execution result from the Chrome extension back to the waiting Agent.
func (s *Service) CompleteRemoteCommand(res RemoteCommandResult) error {
	id := strings.TrimSpace(res.CommandID)
	if id == "" {
		return fmt.Errorf("%w: command_id is required", ErrInvalid)
	}
	if res.DoneAt == "" {
		res.DoneAt = time.Now().UTC().Format(time.RFC3339)
	}
	s.mu.Lock()
	waiter := s.cmdWaiters[id]
	if waiter != nil {
		delete(s.cmdWaiters, id)
	}
	s.mu.Unlock()
	if waiter != nil {
		select {
		case waiter.done <- res:
		default:
		}
	}
	return nil
}
