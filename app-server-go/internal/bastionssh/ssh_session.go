package bastionssh

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/ssh"
)

const (
	ringBufferLimit         = 256 * 1024 // 256 KiB replay buffer per session
	maxCapturedBytes        = 512 * 1024 // 512 KiB max captured output per command
	defaultTermCols         = 120
	defaultTermRows         = 36
	defaultRelayHeartbeat   = 20 * time.Second
	relayLogPollInterval    = 60 * time.Millisecond
)

var (
	ansiCSIRe            = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiOSCRe            = regexp.MustCompile(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)
	ansiTwoRe            = regexp.MustCompile(`\x1b[@-Z\\-_]`)
	ipv4Re               = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	bracketPromptHostRe  = regexp.MustCompile(`^\[[^\]]+@([^\s\]]+)\s+[^\]]+\][#$>%]$`)
	colonPromptHostRe    = regexp.MustCompile(`^[^\s@]+@([^\s:@]+)[:\s].*[#$>%]$`)
	genericShellPromptRe = regexp.MustCompile(
		`^(?:\([^)]+\)\s*)?(?:\[[^\]]+@[^\]]+\][#$>%]|[A-Za-z0-9._-]+@[A-Za-z0-9._-]+[^#$>%]*[#$>%]|(?:bash|sh|zsh|ash|dash)-[0-9.]+[#$]|(?:mysql|mariadb|sqlite|redis|postgres|psql)[^>#$]*[>#=])$`,
	)
	nonPOSIXPromptRe = regexp.MustCompile(
		`(?i)(?:mysql|mariadb|sqlite|redis|postgres|psql|mongo|mongosh|python|ipython|irb|node|ftp|sftp|sqlplus)[^#$]*[>=]$|^(?:>>>|\.\.\.|In \[\d+\]:)`,
	)
	ps2SinglePrefixRe = regexp.MustCompile(`^(?:[A-Za-z0-9_.-]{0,16}>)\s*`)
	ps2BurstPrefixRe  = regexp.MustCompile(`^(?:> )+`)
)

// StripANSI removes terminal CSI/OSC escape sequences and normalizes CRLF to LF.
func StripANSI(s string) string {
	s = ansiOSCRe.ReplaceAllString(s, "")
	s = ansiCSIRe.ReplaceAllString(s, "")
	s = ansiTwoRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

type promptMatcher struct {
	prePrompt string
	hostRe    *regexp.Regexp
}

func newPromptMatcher(prePrompt string) *promptMatcher {
	trimmed := strings.TrimSpace(StripANSI(prePrompt))
	pm := &promptMatcher{prePrompt: trimmed}
	if m := bracketPromptHostRe.FindStringSubmatch(trimmed); len(m) == 2 {
		pm.hostRe = regexp.MustCompile(`^\[[^\]]+@` + regexp.QuoteMeta(m[1]) + `\s+[^\]]+\][#$>%]$`)
	} else if m := colonPromptHostRe.FindStringSubmatch(trimmed); len(m) == 2 {
		pm.hostRe = regexp.MustCompile(`^[^\s@]+@` + regexp.QuoteMeta(m[1]) + `[:\s].*[#$>%]$`)
	}
	return pm
}

func (pm *promptMatcher) Matches(line string) bool {
	trimmed := strings.TrimSpace(StripANSI(line))
	if trimmed == "" {
		return false
	}
	if pm.prePrompt != "" {
		if trimmed == pm.prePrompt {
			return true
		}
		// Never match a prompt line that already has echoed command text typed after prePrompt.
		if strings.HasPrefix(trimmed, pm.prePrompt) && len(trimmed) > len(pm.prePrompt) {
			return false
		}
	}
	if pm.hostRe != nil && pm.hostRe.MatchString(trimmed) {
		return true
	}
	return genericShellPromptRe.MatchString(trimmed)
}

func lastPromptLineFromRing(ring []byte) string {
	clean := StripANSI(string(ring))
	if clean == "" {
		return ""
	}
	if idx := strings.LastIndexByte(clean, '\n'); idx >= 0 {
		tail := strings.TrimSpace(clean[idx+1:])
		if tail != "" {
			return tail
		}
	}
	lines := strings.Split(strings.TrimSpace(clean), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}

func stripEchoedCommand(clean, prePrompt, cmd string) string {
	s := strings.TrimLeft(clean, "\n")
	if s == "" {
		return ""
	}
	work := s
	trimmedPre := strings.TrimSpace(StripANSI(prePrompt))
	if trimmedPre != "" && strings.HasPrefix(work, trimmedPre) {
		work = strings.TrimLeft(work[len(trimmedPre):], " \t")
	}

	// Match command characters sequentially across terminal soft-wraps (\n inserted by column width).
	cmdNoCR := strings.ReplaceAll(strings.TrimSpace(cmd), "\r\n", "\n")
	if cmdNoCR != "" && !strings.Contains(cmdNoCR, "\n") {
		if after, ok := consumeWrappedPrefix(work, cmdNoCR); ok {
			after = strings.TrimLeft(after, " \t")
			after = strings.TrimPrefix(after, "\n")
			return after
		}
		// Fallback: first line had a different prompt prefix (e.g. after cd) followed by cmd.
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			firstLine := strings.TrimSpace(s[:nl])
			if strings.HasSuffix(firstLine, cmdNoCR) {
				return s[nl+1:]
			}
		}
	} else if cmdNoCR != "" {
		// Multi-line command: drop the first echoed line if it ends with the first line of cmd.
		firstCmd := strings.TrimSpace(strings.SplitN(cmdNoCR, "\n", 2)[0])
		if nl := strings.IndexByte(s, '\n'); nl >= 0 && firstCmd != "" {
			firstLine := strings.TrimSpace(s[:nl])
			if strings.HasSuffix(firstLine, firstCmd) {
				return s[nl+1:]
			}
		}
	}
	return s
}

func consumeWrappedPrefix(text, prefix string) (string, bool) {
	ti := 0
	for pi := 0; pi < len(prefix); pi++ {
		for ti < len(text) && (text[ti] == '\n' || text[ti] == '\r') {
			ti++
		}
		if ti >= len(text) || text[ti] != prefix[pi] {
			return "", false
		}
		ti++
	}
	return text[ti:], true
}

func shouldWrapCompoundShell(prePrompt, cmd string) bool {
	if !strings.ContainsAny(cmd, "\r\n") {
		return false
	}
	trimmedPre := strings.TrimSpace(StripANSI(prePrompt))
	if trimmedPre == "" {
		return true
	}
	if nonPOSIXPromptRe.MatchString(trimmedPre) {
		return false
	}
	last := trimmedPre[len(trimmedPre)-1]
	return last == '#' || last == '$' || last == '%'
}

func wrapCompoundShellCommand(cmd string) (wireCmd, normalizedBody string) {
	body := strings.ReplaceAll(strings.TrimSpace(cmd), "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	trailingSlashes := 0
	for i := len(body) - 1; i >= 0 && body[i] == '\\'; i-- {
		trailingSlashes++
	}
	if trailingSlashes%2 == 1 {
		return "{\n" + body + "\n\n}", body
	}
	return "{\n" + body + "\n}", body
}

func stripOptionalPS2(line string) (rest string, hadPS2 bool) {
	if loc := ps2SinglePrefixRe.FindStringIndex(line); loc != nil {
		return line[loc[1]:], true
	}
	return line, false
}

// stripCompoundEcho strips the echoed `{\n...\n}` compound shell wrapper (including
// PS2 continuation prompts like `> ` / `cursh> `, terminal column soft-wraps, and
// non-readline `/bin/sh` trailing `> > > ` bursts) and reports whether the closing
// `}` echo line was found.
func stripCompoundEcho(clean, prePrompt, originalBody string) (string, bool) {
	s := strings.TrimLeft(clean, "\n")
	if s == "" {
		return "", false
	}
	work := s
	trimmedPre := strings.TrimSpace(StripANSI(prePrompt))
	if trimmedPre != "" && strings.HasPrefix(work, trimmedPre) {
		work = strings.TrimLeft(work[len(trimmedPre):], " \t")
	} else if nl := strings.IndexByte(work, '\n'); nl >= 0 {
		firstLine := strings.TrimSpace(work[:nl])
		if firstLine != "{" && strings.HasSuffix(firstLine, "{") {
			prefix := strings.TrimSpace(strings.TrimSuffix(firstLine, "{"))
			if newPromptMatcher(prePrompt).Matches(prefix) {
				work = "{" + work[nl:]
			}
		}
	}
	if !strings.HasPrefix(work, "{") {
		return "", false
	}
	afterOpen := strings.TrimLeft(work[1:], " \t")
	if !strings.HasPrefix(afterOpen, "\n") {
		return "", false
	}
	afterOpen = afterOpen[1:]

	origLines := strings.Split(originalBody, "\n")

	// Primary pass: match each original script line in order across PS2 prefixes and column soft-wraps.
	cur := afterOpen
	sawInlinePS2 := false
	matchedAll := true
	for _, origLine := range origLines {
		trimmedLine := strings.TrimSpace(origLine)
		if afterPS2, ok := stripOptionalPS2(cur); ok {
			sawInlinePS2 = true
			cur = afterPS2
		}
		cur = strings.TrimLeft(cur, " \t")
		if trimmedLine == "" {
			if strings.HasPrefix(cur, "\n") {
				cur = cur[1:]
			}
			continue
		}
		after, ok := consumeWrappedPrefix(cur, trimmedLine)
		if !ok {
			matchedAll = false
			break
		}
		after = strings.TrimLeft(after, " \t")
		if strings.HasPrefix(after, "\n") {
			after = after[1:]
		}
		cur = after
	}

	if matchedAll {
		// Skip any extra blank line (e.g. from dangling line-continuation protection).
		for {
			probe := cur
			if afterPS2, ok := stripOptionalPS2(probe); ok {
				sawInlinePS2 = true
				probe = afterPS2
			}
			probe = strings.TrimLeft(probe, " \t")
			if strings.HasPrefix(probe, "\n") {
				cur = probe[1:]
				continue
			}
			cur = probe
			break
		}
		if strings.HasPrefix(cur, "}") {
			out := strings.TrimLeft(cur[1:], " \t")
			if out == "" || strings.HasPrefix(out, "\n") {
				out = strings.TrimPrefix(out, "\n")
				if !sawInlinePS2 {
					out = ps2BurstPrefixRe.ReplaceAllString(out, "")
				}
				return out, true
			}
		}
	}

	// Fallback pass: count inner closing-brace lines in originalBody and locate the outer `}` line.
	innerBraces := 0
	for _, line := range origLines {
		if strings.TrimSpace(line) == "}" {
			innerBraces++
		}
	}
	targetBrace := innerBraces + 1
	seenBraces := 0
	fallbackPS2 := false
	pos := 0
	for pos <= len(afterOpen) {
		nl := strings.IndexByte(afterOpen[pos:], '\n')
		var line string
		var nextPos int
		if nl < 0 {
			line = afterOpen[pos:]
			nextPos = len(afterOpen)
		} else {
			line = afterOpen[pos : pos+nl]
			nextPos = pos + nl + 1
		}
		stripped, hadPS2 := stripOptionalPS2(strings.TrimLeft(line, " \t"))
		if hadPS2 {
			fallbackPS2 = true
		}
		if strings.TrimSpace(stripped) == "}" {
			seenBraces++
			if seenBraces == targetBrace {
				out := afterOpen[nextPos:]
				if !fallbackPS2 {
					out = ps2BurstPrefixRe.ReplaceAllString(out, "")
				}
				return out, true
			}
		}
		if nl < 0 {
			break
		}
		pos = nextPos
	}
	return "", false
}

type activeCapture struct {
	mu              sync.Mutex
	buf             bytes.Buffer
	prePrompt       string
	cmd             string
	wrappedCompound bool
	relayMode       bool
	matcher         *promptMatcher
	dispatched      bool
	dispatchedAt    time.Time
	sawCommit       bool
	lastCommitAt    time.Time
	liveAtPrompt    bool
	livePromptAt    time.Time
	done            chan struct{}
	once            sync.Once
	output          string
	matched         bool
}

func newActiveCapture(prePrompt, cmd string, relayMode, wrappedCompound bool) *activeCapture {
	now := time.Now()
	c := &activeCapture{
		prePrompt:       strings.TrimSpace(StripANSI(prePrompt)),
		cmd:             cmd,
		wrappedCompound: wrappedCompound,
		relayMode:       relayMode,
		matcher:         newPromptMatcher(prePrompt),
		dispatched:      !relayMode,
		done:            make(chan struct{}),
	}
	if !relayMode {
		c.dispatchedAt = now
	}
	return c
}

func (c *activeCapture) markDispatched() {
	c.mu.Lock()
	c.dispatched = true
	c.dispatchedAt = time.Now()
	c.mu.Unlock()
}

func (c *activeCapture) feed(chunk []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.matched || (c.relayMode && !c.dispatched) {
		return
	}
	if c.buf.Len() < maxCapturedBytes {
		remain := maxCapturedBytes - c.buf.Len()
		if len(chunk) > remain {
			c.buf.Write(chunk[:remain])
		} else {
			c.buf.Write(chunk)
		}
	}
	c.sawCommit = true
	c.lastCommitAt = time.Now()

	if c.relayMode {
		// New committed lines arrived from Xshell/SecureCRT log; wait for next live cursor prompt confirmation.
		c.liveAtPrompt = false
		return
	}

	// Direct SSH PTY: prompt arrives directly in stdout without trailing newline.
	clean := StripANSI(c.buf.String())
	lastNL := strings.LastIndexByte(clean, '\n')
	if lastNL < 0 {
		c.liveAtPrompt = false
		return
	}
	tail := clean[lastNL+1:]
	if c.matcher.Matches(tail) {
		c.liveAtPrompt = true
		c.livePromptAt = time.Now()
	} else {
		c.liveAtPrompt = false
	}
}

func (c *activeCapture) observeLiveLine(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.matched || !c.dispatched || !c.sawCommit {
		return
	}
	if c.matcher.Matches(line) {
		if !c.liveAtPrompt {
			c.liveAtPrompt = true
			c.livePromptAt = time.Now()
		}
	} else {
		c.liveAtPrompt = false
	}
}

func (c *activeCapture) stripCapturedEchoLocked(clean string) (string, bool) {
	if c.wrappedCompound {
		if body, ok := stripCompoundEcho(clean, c.prePrompt, c.cmd); ok {
			return body, true
		}
	}
	return stripEchoedCommand(clean, c.prePrompt, c.cmd), false
}

func (c *activeCapture) tryFinalize(quietWindow, promptStableWindow time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.matched {
		return true
	}
	if !c.dispatched || !c.sawCommit || !c.liveAtPrompt {
		return false
	}
	if time.Since(c.lastCommitAt) < quietWindow || time.Since(c.livePromptAt) < promptStableWindow {
		return false
	}
	clean := StripANSI(c.buf.String())
	// Strip any trailing bare prompt line (present on direct SSH PTY or screen-diff fallback).
	trimmedClean := strings.TrimRight(clean, "\n")
	if lastNL := strings.LastIndexByte(trimmedClean, '\n'); lastNL >= 0 {
		if c.matcher.Matches(trimmedClean[lastNL+1:]) {
			clean = trimmedClean[:lastNL]
		}
	} else if c.matcher.Matches(trimmedClean) {
		clean = ""
	}
	body, compoundClosed := c.stripCapturedEchoLocked(clean)
	// When we wrapped a multi-line script in `{ ... }`, avoid finalizing prematurely
	// while the terminal is still echoing the script lines before `}` arrives (with a
	// 2s fallback for stty -echo shells that never echo commands).
	if c.wrappedCompound && !compoundClosed && !c.dispatchedAt.IsZero() && time.Since(c.dispatchedAt) < 2*time.Second {
		return false
	}
	c.output = strings.Trim(body, "\n")
	c.matched = true
	c.once.Do(func() { close(c.done) })
	return true
}

func (c *activeCapture) partial() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	clean := StripANSI(c.buf.String())
	body, _ := c.stripCapturedEchoLocked(clean)
	return strings.TrimSpace(body)
}

// SSHSession wraps a live bastion SSH channel — either a direct SSH PTY or an official
// Xshell / SecureCRT client script relay — with replay buffer, WebSocket fanout, and command execution.
type SSHSession struct {
	ID          string
	Title       string // guarded by mu for concurrent title updates; read via GetTitle()
	Host        string
	Port        int
	Username    string
	ClientType  string // "direct_ssh" | "xshell" | "securecrt"
	ConnectedAt time.Time

	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser

	// Official client relay backing fields (active when relayMode == true).
	relayMode bool
	logPath   string
	stopCh    chan struct{}
	stopOnce  sync.Once

	mu          sync.RWMutex
	closed      bool
	closedAt    time.Time
	closeReason string
	lastActive  time.Time
	lastPoll    time.Time
	outQueue    bytes.Buffer
	ring        []byte
	liveLine    string // uncommitted active cursor line (e.g. shell prompt) synced from official client
	subs        map[int]chan []byte
	nextSubID   int
	capture           *activeCapture
	busy              bool
	onClose           func(*SSHSession)
	boundAgentID      string
	boundSessionID    string
	boundSessionTitle string
	boundClientKind   string

	execMu sync.Mutex // serializes sentinel ExecCommand invocations on this PTY
}

// ClientRelayConfig configures a session backed by an official Xshell / SecureCRT client script.
type ClientRelayConfig struct {
	ClientType        string
	Title             string
	Host              string
	Username          string
	LogsDir           string
	InitialScreen     string
	InitialLiveLine   string
	HeartbeatWindow   time.Duration
	BoundAgentID      string
	BoundSessionID    string
	BoundSessionTitle string
	BoundClientKind   string
}

// NewClientRelaySession creates a session bridged from an already-logged-in official terminal client
// (such as NetSarang Xshell or VanDyke SecureCRT) via its documented scripting API.
func NewClientRelaySession(cfg ClientRelayConfig, onClose func(*SSHSession)) (*SSHSession, error) {
	clientType := strings.ToLower(strings.TrimSpace(cfg.ClientType))
	switch clientType {
	case ClientXshell, ClientSecureCRT:
	default:
		clientType = ClientXshell
	}

	title := strings.TrimSpace(cfg.Title)
	if title == "" {
		if clientType == ClientSecureCRT {
			title = "SecureCRT 终端"
		} else {
			title = "Xshell 终端"
		}
	}
	host := strings.TrimSpace(cfg.Host)
	username := strings.TrimSpace(cfg.Username)
	inferredHost, inferredUser := parseClientTitle(title, clientType)
	if host == "" {
		host = inferredHost
	}
	if username == "" {
		username = inferredUser
	}

	id := "bs_" + randomHex(6)
	logPath := ""
	if strings.TrimSpace(cfg.LogsDir) != "" {
		if err := os.MkdirAll(cfg.LogsDir, 0o700); err != nil {
			return nil, fmt.Errorf("创建终端桥接日志目录失败: %w", err)
		}
		logPath = filepath.Join(cfg.LogsDir, id+".log")
	}

	now := time.Now().UTC()
	hbWindow := cfg.HeartbeatWindow
	if hbWindow <= 0 {
		hbWindow = defaultRelayHeartbeat
	}

	s := &SSHSession{
		ID:                id,
		Title:             title,
		Host:              host,
		Port:              22,
		Username:          username,
		ClientType:        clientType,
		ConnectedAt:       now,
		relayMode:         true,
		logPath:           logPath,
		stopCh:            make(chan struct{}),
		lastActive:        now,
		lastPoll:          now,
		subs:              make(map[int]chan []byte),
		onClose:           onClose,
		boundAgentID:      strings.TrimSpace(cfg.BoundAgentID),
		boundSessionID:    strings.TrimSpace(cfg.BoundSessionID),
		boundSessionTitle: strings.TrimSpace(cfg.BoundSessionTitle),
		boundClientKind:   normalizeClientKind(cfg.BoundClientKind),
	}

	if initText := strings.TrimRight(cfg.InitialScreen, "\r\n"); initText != "" {
		var prevCR bool
		norm := normalizeChunkCRLF(&prevCR, []byte(initText+"\r\n"))
		s.ring = append(s.ring, norm...)
		if len(s.ring) > ringBufferLimit {
			s.ring = append([]byte(nil), s.ring[len(s.ring)-ringBufferLimit:]...)
		}
	}
	if live := sanitizeSingleLine(cfg.InitialLiveLine); live != "" {
		s.liveLine = live
	}

	if logPath != "" {
		go s.tailLogFile()
	}
	go s.relayWatchdogLoop(hbWindow)
	return s, nil
}

func parseClientTitle(title, clientType string) (host, username string) {
	cleaned := strings.TrimSpace(strings.TrimPrefix(title, "[星序]"))
	cleaned = strings.TrimSpace(cleaned)
	if ip := ipv4Re.FindString(cleaned); ip != "" {
		host = ip
	}
	if atIdx := strings.Index(cleaned, "@"); atIdx > 0 {
		candUser := strings.TrimSpace(cleaned[:atIdx])
		if candUser != "" && !strings.ContainsAny(candUser, " \t/\\") {
			username = candUser
		}
		if host == "" {
			after := strings.TrimSpace(cleaned[atIdx+1:])
			if fields := strings.Fields(after); len(fields) > 0 {
				host = strings.TrimRight(fields[0], ":;,")
			}
		}
	}
	if host == "" {
		if cleaned != "" {
			host = cleaned
		} else {
			host = clientType
		}
	}
	if username == "" {
		username = clientType
	}
	return host, username
}

// LogFilePath returns the server-owned log path used for official client real-time output tailing.
func (s *SSHSession) LogFilePath() string {
	return s.logPath
}

// GetTitle returns the session's current display title safely across goroutines.
func (s *SSHSession) GetTitle() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Title
}

// UpdateTitle updates the session title when an official client tab title changes dynamically.
func (s *SSHSession) UpdateTitle(newTitle string) bool {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(newTitle), "[星序]"))
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.Title == trimmed {
		return false
	}
	s.Title = trimmed
	return true
}

// BindChatSession binds or rebinds this bridged terminal to a specific Astrorder chat session.
func (s *SSHSession) BindChatSession(agentID, sessionID, title string) bool {
	return s.BindChatSessionWithClient(agentID, sessionID, title, "")
}

// BindChatSessionWithClient binds or rebinds this bridged terminal to a specific chat session
// and records which UI client ("mygo" | "webview" | "browser") owns the binding.
func (s *SSHSession) BindChatSessionWithClient(agentID, sessionID, title, clientKind string) bool {
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	stitle := strings.TrimSpace(title)
	ckind := normalizeClientKind(clientKind)
	if sid == "" {
		aid = ""
		stitle = ""
		ckind = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boundAgentID == aid && s.boundSessionID == sid && s.boundSessionTitle == stitle && s.boundClientKind == ckind {
		return false
	}
	s.boundAgentID = aid
	s.boundSessionID = sid
	s.boundSessionTitle = stitle
	s.boundClientKind = ckind
	return true
}

// BoundChatSession returns the Astrorder chat session this bridged terminal belongs to.
func (s *SSHSession) BoundChatSession() (agentID, sessionID, title string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.boundAgentID, s.boundSessionID, s.boundSessionTitle
}

// BoundClientKind returns the normalized UI client kind ("mygo" | "webview" | "browser" | "") owning this session.
func (s *SSHSession) BoundClientKind() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.boundClientKind
}

// DrainPendingInput atomically drains any queued input bytes waiting for an official client script poll
// and refreshes the client's heartbeat timestamp without blocking.
func (s *SSHSession) DrainPendingInput() (data []byte, closed bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, true
	}
	s.lastPoll = time.Now().UTC()
	if s.outQueue.Len() == 0 {
		s.mu.Unlock()
		return nil, false
	}
	data = append([]byte(nil), s.outQueue.Bytes()...)
	s.outQueue.Reset()
	capRef := s.capture
	s.mu.Unlock()
	if capRef != nil {
		capRef.markDispatched()
	}
	return data, false
}

// PushClientOutput ingests output pushed directly by an official client script (initial screen snapshot
// or fallback screen capture when native session logging is unavailable).
func (s *SSHSession) PushClientOutput(chunk []byte) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("远程终端连接已断开")
	}
	s.lastPoll = time.Now().UTC()
	s.mu.Unlock()
	if len(chunk) == 0 {
		return nil
	}
	var prevCR bool
	norm := normalizeChunkCRLF(&prevCR, chunk)
	s.appendAndBroadcast(norm)
	// Fallback screen-diff mode pushes screen lines including the active prompt line.
	s.mu.RLock()
	capRef := s.capture
	s.mu.RUnlock()
	if capRef != nil {
		if lastLine := lastPromptLineFromRing(norm); lastLine != "" {
			capRef.observeLiveLine(lastLine)
		}
	}
	return nil
}

func sanitizeSingleLine(line string) string {
	line = strings.ReplaceAll(line, "\r", "")
	line = strings.ReplaceAll(line, "\n", "")
	return line
}

// UpdateLiveLine updates the active uncommitted cursor line (such as a shell prompt or in-progress
// command input) reported by an official client script whose native log file is line-buffered.
// It updates connected xterm.js viewers in-place via CR + Erase-Line without polluting command capture.
func (s *SSHSession) UpdateLiveLine(line string) {
	clean := sanitizeSingleLine(line)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	capRef := s.capture
	unchanged := s.liveLine == clean
	if !unchanged {
		s.liveLine = clean
	}
	var subs []chan []byte
	if !unchanged {
		subs = make([]chan []byte, 0, len(s.subs))
		for _, ch := range s.subs {
			subs = append(subs, ch)
		}
	}
	s.mu.Unlock()

	if capRef != nil {
		capRef.observeLiveLine(clean)
	}
	if unchanged {
		return
	}

	frame := make([]byte, 0, len(clean)+5)
	frame = append(frame, '\r', '\x1b', '[', '2', 'K')
	frame = append(frame, clean...)
	for _, ch := range subs {
		select {
		case ch <- frame:
		default:
		}
	}
}

func normalizeChunkCRLF(prevEndedWithCR *bool, chunk []byte) []byte {
	out := make([]byte, 0, len(chunk)+16)
	prevCR := *prevEndedWithCR
	for _, b := range chunk {
		if b == '\n' && !prevCR {
			out = append(out, '\r', '\n')
		} else {
			out = append(out, b)
		}
		prevCR = (b == '\r')
	}
	*prevEndedWithCR = prevCR
	return out
}

// decodeLogChunk transparently decodes UTF-16 LE (default for Windows Xshell logs),
// UTF-16 BE, or UTF-8 (with or without BOM) across arbitrary chunk boundaries.
func decodeLogChunk(encoding *string, pending *[]byte, raw []byte) []byte {
	var buf []byte
	if len(*pending) > 0 {
		buf = make([]byte, 0, len(*pending)+len(raw))
		buf = append(buf, *pending...)
		buf = append(buf, raw...)
		*pending = (*pending)[:0]
	} else {
		buf = raw
	}
	if len(buf) == 0 {
		return nil
	}

	if *encoding == "" {
		if len(buf) < 2 {
			*pending = append((*pending)[:0], buf...)
			return nil
		}
		switch {
		case buf[0] == 0xFF && buf[1] == 0xFE:
			*encoding = "utf16le"
			buf = buf[2:]
		case buf[0] == 0xFE && buf[1] == 0xFF:
			*encoding = "utf16be"
			buf = buf[2:]
		case buf[0] == 0xEF && buf[1] == 0xBB:
			if len(buf) < 3 {
				*pending = append((*pending)[:0], buf...)
				return nil
			}
			*encoding = "utf8"
			if buf[2] == 0xBF {
				buf = buf[3:]
			}
		default:
			*encoding = "utf8"
		}
	}

	if *encoding == "utf8" {
		if len(buf) == 0 {
			return nil
		}
		out := make([]byte, len(buf))
		copy(out, buf)
		return out
	}

	if len(buf) < 2 {
		if len(buf) == 1 {
			*pending = append((*pending)[:0], buf[0])
		}
		return nil
	}
	if len(buf)%2 == 1 {
		*pending = append((*pending)[:0], buf[len(buf)-1])
		buf = buf[:len(buf)-1]
	}

	u16 := make([]uint16, len(buf)/2)
	if *encoding == "utf16le" {
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(buf[i*2 : i*2+2])
		}
	} else {
		for i := range u16 {
			u16[i] = binary.BigEndian.Uint16(buf[i*2 : i*2+2])
		}
	}

	// Preserve a trailing unpaired high surrogate until the next chunk arrives.
	if n := len(u16); n > 0 && u16[n-1] >= 0xD800 && u16[n-1] <= 0xDBFF {
		tailBytes := buf[(n-1)*2 : n*2]
		carry := make([]byte, 0, 2+len(*pending))
		carry = append(carry, tailBytes...)
		carry = append(carry, *pending...)
		*pending = carry
		u16 = u16[:n-1]
	}
	if len(u16) == 0 {
		return nil
	}
	return []byte(string(utf16.Decode(u16)))
}

func (s *SSHSession) tailLogFile() {
	ticker := time.NewTicker(relayLogPollInterval)
	defer ticker.Stop()

	var offset int64
	var prevCR bool
	var encoding string
	var pending []byte
	buf := make([]byte, 32*1024)

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			st, err := os.Stat(s.logPath)
			if err != nil {
				continue
			}
			size := st.Size()
			if size < offset {
				offset = 0
				prevCR = false
				encoding = ""
				pending = pending[:0]
			}
			if size <= offset {
				continue
			}
			f, err := os.Open(s.logPath)
			if err != nil {
				continue
			}
			if offset > 0 {
				if _, seekErr := f.Seek(offset, io.SeekStart); seekErr != nil {
					_ = f.Close()
					continue
				}
			}
			for {
				n, readErr := f.Read(buf)
				if n > 0 {
					offset += int64(n)
					decoded := decodeLogChunk(&encoding, &pending, buf[:n])
					if len(decoded) > 0 {
						s.appendAndBroadcast(normalizeChunkCRLF(&prevCR, decoded))
					}
				}
				if readErr != nil {
					break
				}
			}
			_ = f.Close()
		}
	}
}

func (s *SSHSession) relayWatchdogLoop(window time.Duration) {
	interval := window / 4
	if interval < 50*time.Millisecond {
		interval = 50 * time.Millisecond
	}
	if interval > 2*time.Second {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.mu.RLock()
			closed := s.closed
			last := s.lastPoll
			s.mu.RUnlock()
			if closed {
				return
			}
			if time.Since(last) > window {
				s.markClosed("官方终端桥接心跳超时（客户端标签页已关闭或脚本已停止）")
				return
			}
		}
	}
}

// DialSSHSession dials the bastion SSH server using modern + legacy bastion-compatible algorithms,
// immediately discards the ephemeral password/key after handshake, and opens an interactive xterm PTY.
func DialSSHSession(ctx context.Context, cfg DialConfig, onClose func(*SSHSession)) (*SSHSession, error) {
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return nil, errors.New("主机地址不能为空")
	}
	port := cfg.Port
	if port <= 0 || port > 65535 {
		port = 22
	}
	username := strings.TrimSpace(cfg.Username)
	if username == "" {
		username = "root"
	}

	var authMethods []ssh.AuthMethod
	if strings.TrimSpace(cfg.PrivateKeyPEM) != "" {
		var signer ssh.Signer
		var err error
		if cfg.Password != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(cfg.PrivateKeyPEM), []byte(cfg.Password))
		}
		if signer == nil {
			signer, err = ssh.ParsePrivateKey([]byte(cfg.PrivateKeyPEM))
		}
		if err != nil {
			return nil, fmt.Errorf("解析 SSH 私钥失败（如为 PuTTY .ppk 请先转换为 OpenSSH 格式）: %w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}

	ephemeralPW := cfg.Password
	// Immediately clear struct copies before any further work.
	cfg.Password = ""
	cfg.PrivateKeyPEM = ""

	if ephemeralPW != "" {
		pwCopy := ephemeralPW
		authMethods = append(authMethods, ssh.Password(pwCopy))
		var kiUsed bool
		authMethods = append(authMethods, ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			if len(questions) == 0 {
				return answers, nil
			}
			if kiUsed {
				return nil, errors.New("堡垒机要求额外的交互式认证（如二次验证码），请在终端确认或检查一次性凭据")
			}
			kiUsed = true
			for i := range questions {
				answers[i] = pwCopy
			}
			return answers, nil
		}))
	}

	// Broad algorithm list to stay compatible with both modern OpenSSH and older Chinese enterprise bastions.
	sshCfg := &ssh.ClientConfig{
		User: username,
		Auth: authMethods,
		// Bastion SSO sessions connect to ephemeral proxy endpoints; host keys are controlled by the bastion.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         15 * time.Second,
		Config: ssh.Config{
			KeyExchanges: []string{
				"curve25519-sha256",
				"curve25519-sha256@libssh.org",
				"ecdh-sha2-nistp256",
				"ecdh-sha2-nistp384",
				"ecdh-sha2-nistp521",
				"diffie-hellman-group14-sha256",
				"diffie-hellman-group-exchange-sha256",
				"diffie-hellman-group14-sha1",
				"diffie-hellman-group-exchange-sha1",
				"diffie-hellman-group1-sha1",
			},
			Ciphers: []string{
				"aes128-gcm@openssh.com",
				"aes256-gcm@openssh.com",
				"chacha20-poly1305@openssh.com",
				"aes128-ctr",
				"aes192-ctr",
				"aes256-ctr",
				"aes128-cbc",
				"aes256-cbc",
				"3des-cbc",
			},
			MACs: []string{
				"hmac-sha2-256-etm@openssh.com",
				"hmac-sha2-512-etm@openssh.com",
				"hmac-sha2-256",
				"hmac-sha2-512",
				"hmac-sha1",
			},
		},
		HostKeyAlgorithms: []string{
			ssh.KeyAlgoED25519,
			ssh.KeyAlgoECDSA256,
			ssh.KeyAlgoECDSA384,
			ssh.KeyAlgoECDSA521,
			ssh.KeyAlgoRSASHA512,
			ssh.KeyAlgoRSASHA256,
			ssh.KeyAlgoRSA,
		},
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("连接堡垒机 %s 失败: %w", addr, err)
	}

	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, sshCfg)
	// Erase ephemeral auth closures immediately after handshake.
	ephemeralPW = ""
	sshCfg.Auth = nil
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("堡垒机 SSH 鉴权/握手失败 (%s): %w", addr, err)
	}
	client := ssh.NewClient(c, chans, reqs)

	sess, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("创建堡垒机 SSH 会话通道失败: %w", err)
	}

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", defaultTermRows, defaultTermCols, modes); err != nil {
		_ = sess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("申请堡垒机 PTY 终端失败: %w", err)
	}

	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("获取终端输入管道失败: %w", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("获取终端输出管道失败: %w", err)
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		_ = sess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("获取终端错误管道失败: %w", err)
	}

	if err := sess.Shell(); err != nil {
		_ = sess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("启动堡垒机交互 Shell 失败: %w", err)
	}

	now := time.Now().UTC()
	title := strings.TrimSpace(cfg.Title)
	if title == "" {
		title = fmt.Sprintf("%s@%s", username, host)
	}

	s := &SSHSession{
		ID:                "bs_" + randomHex(6),
		Title:             title,
		Host:              host,
		Port:              port,
		Username:          username,
		ClientType:        ClientDirectSSH,
		ConnectedAt:       now,
		lastActive:        now,
		client:            client,
		session:           sess,
		stdin:             stdin,
		subs:              make(map[int]chan []byte),
		onClose:           onClose,
		boundAgentID:      strings.TrimSpace(cfg.BoundAgentID),
		boundSessionID:    strings.TrimSpace(cfg.BoundSessionID),
		boundSessionTitle: strings.TrimSpace(cfg.BoundSessionTitle),
		boundClientKind:   normalizeClientKind(cfg.BoundClientKind),
	}

	go s.pumpOutput(stdout)
	go s.pumpOutput(stderr)
	go s.waitExit()
	go s.keepAliveLoop()

	return s, nil
}

func (s *SSHSession) pumpOutput(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.appendAndBroadcast(chunk)
		}
		if err != nil {
			return
		}
	}
}

func (s *SSHSession) waitExit() {
	err := s.session.Wait()
	reason := "堡垒机会话已结束"
	if err != nil {
		reason = fmt.Sprintf("堡垒机连接断开: %v", err)
	}
	s.markClosed(reason)
}

func (s *SSHSession) keepAliveLoop() {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		s.mu.RLock()
		closed := s.closed
		s.mu.RUnlock()
		if closed {
			return
		}
		_, _, err := s.client.SendRequest("keepalive@openssh.com", true, nil)
		if err != nil {
			s.markClosed("堡垒机连接超时断开")
			return
		}
	}
}

func (s *SSHSession) appendAndBroadcast(chunk []byte) {
	s.mu.Lock()
	hadLiveLine := s.liveLine != ""
	s.liveLine = ""
	s.lastActive = time.Now().UTC()
	s.ring = append(s.ring, chunk...)
	if len(s.ring) > ringBufferLimit {
		s.ring = append([]byte(nil), s.ring[len(s.ring)-ringBufferLimit:]...)
	}
	capRef := s.capture
	subs := make([]chan []byte, 0, len(s.subs))
	for _, ch := range s.subs {
		subs = append(subs, ch)
	}
	s.mu.Unlock()

	if capRef != nil {
		capRef.feed(chunk)
	}
	wsChunk := chunk
	if hadLiveLine {
		wsChunk = make([]byte, 0, len(chunk)+5)
		wsChunk = append(wsChunk, '\r', '\x1b', '[', '2', 'K')
		wsChunk = append(wsChunk, chunk...)
	}
	for _, ch := range subs {
		select {
		case ch <- wsChunk:
		default:
			// Drop slow viewer frame rather than blocking PTY pump.
		}
	}
}

func (s *SSHSession) markClosed(reason string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.closedAt = time.Now().UTC()
	s.closeReason = reason
	capRef := s.capture
	subs := make([]chan []byte, 0, len(s.subs))
	for id, ch := range s.subs {
		subs = append(subs, ch)
		delete(s.subs, id)
	}
	cb := s.onClose
	s.mu.Unlock()

	if capRef != nil {
		capRef.once.Do(func() { close(capRef.done) })
	}
	for _, ch := range subs {
		close(ch)
	}
	if s.stopCh != nil {
		s.stopOnce.Do(func() { close(s.stopCh) })
	}
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.session != nil {
		_ = s.session.Close()
	}
	if s.client != nil {
		_ = s.client.Close()
	}
	if s.logPath != "" {
		_ = os.Remove(s.logPath)
	}
	if cb != nil {
		cb(s)
	}
}

// Close explicitly disconnects the bastion SSH session.
func (s *SSHSession) Close(reason string) {
	if reason == "" {
		reason = "已手动断开连接"
	}
	s.markClosed(reason)
}

// Subscribe attaches a live stream listener and returns the current replay buffer snapshot + unsubscribe hook.
func (s *SSHSession) Subscribe() (replay []byte, ch <-chan []byte, unsubscribe func(), closed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	replay = append([]byte(nil), s.ring...)
	if s.closed {
		return replay, nil, func() {}, true
	}
	if s.liveLine != "" {
		replay = append(replay, s.liveLine...)
	}
	id := s.nextSubID
	s.nextSubID++
	c := make(chan []byte, 128)
	s.subs[id] = c
	unsub := func() {
		s.mu.Lock()
		if existing, ok := s.subs[id]; ok {
			delete(s.subs, id)
			close(existing)
		}
		s.mu.Unlock()
	}
	return replay, c, unsub, false
}

// WriteInput sends raw user keystrokes or command bytes into the live PTY or official client queue.
func (s *SSHSession) WriteInput(data []byte) error {
	if s.relayMode {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return errors.New("远程终端连接已断开")
		}
		_, _ = s.outQueue.Write(data)
		s.lastActive = time.Now().UTC()
		return nil
	}
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return errors.New("远程终端连接已断开")
	}
	_, err := s.stdin.Write(data)
	if err == nil {
		s.mu.Lock()
		s.lastActive = time.Now().UTC()
		s.mu.Unlock()
	}
	return err
}

// Interrupt sends Ctrl+C (0x03) to interrupt the foreground command in the bastion PTY.
func (s *SSHSession) Interrupt() error {
	return s.WriteInput([]byte{0x03})
}

// Resize updates the remote bastion PTY window dimensions.
func (s *SSHSession) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 || s.relayMode || s.session == nil {
		return nil
	}
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return nil
	}
	return s.session.WindowChange(rows, cols)
}

// TailText returns the last maxLines lines of ANSI-stripped terminal output from the ring buffer.
func (s *SSHSession) TailText(maxLines int) string {
	if maxLines <= 0 {
		maxLines = 40
	}
	s.mu.RLock()
	raw := string(s.ring)
	live := s.liveLine
	s.mu.RUnlock()
	if live != "" {
		raw += live
	}
	clean := StripANSI(raw)
	lines := strings.Split(clean, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// Summary builds a non-secret status view of this session.
func (s *SSHSession) Summary() SessionSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	state := "connected"
	closedAt := ""
	if s.closed {
		state = "closed"
		closedAt = s.closedAt.Format(time.RFC3339)
	}
	cleanTail := StripANSI(string(s.ring))
	tailLines := strings.Split(strings.TrimSpace(cleanTail), "\n")
	if len(tailLines) > 4 {
		tailLines = tailLines[len(tailLines)-4:]
	}
	return SessionSummary{
		ID:                s.ID,
		Title:             s.Title,
		Host:              s.Host,
		Port:              s.Port,
		Username:          s.Username,
		ClientType:        s.ClientType,
		State:             state,
		ConnectedAt:       s.ConnectedAt.Format(time.RFC3339),
		LastActiveAt:      s.lastActive.Format(time.RFC3339),
		ClosedAt:          closedAt,
		CloseReason:       s.closeReason,
		TailPreview:       strings.Join(tailLines, "\n"),
		Busy:              s.busy,
		BoundAgentID:      s.boundAgentID,
		BoundSessionID:    s.boundSessionID,
		BoundSessionTitle: s.boundSessionTitle,
		BoundClientKind:   s.boundClientKind,
	}
}

// ExecCommand executes the exact raw shell command cleanly on the live terminal (zero printf
// wrapper pollution in Xshell, bash history, or bastion audit logs), detects completion when the
// shell returns quietly to its prompt, and returns ANSI-stripped command output.
// Because no artificial exit-code echo is injected, exitCode is -1 (unknown / inspect output).
func (s *SSHSession) ExecCommand(ctx context.Context, cmd string, timeout time.Duration) (output string, exitCode int, timedOut bool, err error) {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return "", -1, false, errors.New("命令不能为空")
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if timeout > 5*time.Minute {
		timeout = 5 * time.Minute
	}

	s.execMu.Lock()
	defer s.execMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", -1, false, errors.New("远程终端连接已断开")
	}
	prePrompt := strings.TrimSpace(StripANSI(s.liveLine))
	if prePrompt == "" {
		prePrompt = lastPromptLineFromRing(s.ring)
	}
	wireCmd := trimmed
	captureCmd := trimmed
	wrappedCompound := shouldWrapCompoundShell(prePrompt, trimmed)
	if wrappedCompound {
		wireCmd, captureCmd = wrapCompoundShellCommand(trimmed)
	}
	capRef := newActiveCapture(prePrompt, captureCmd, s.relayMode, wrappedCompound)
	s.capture = capRef
	s.busy = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.capture == capRef {
			s.capture = nil
		}
		s.busy = false
		s.mu.Unlock()
	}()

	if err := s.WriteInput([]byte(wireCmd + "\n")); err != nil {
		return "", -1, false, err
	}

	quietWindow := 220 * time.Millisecond
	promptStableWindow := 120 * time.Millisecond
	if wrappedCompound || strings.ContainsAny(trimmed, "\r\n") {
		quietWindow = 500 * time.Millisecond
		promptStableWindow = 250 * time.Millisecond
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	checkTicker := time.NewTicker(40 * time.Millisecond)
	defer checkTicker.Stop()

	for {
		select {
		case <-checkTicker.C:
			capRef.tryFinalize(quietWindow, promptStableWindow)
		case <-capRef.done:
			capRef.mu.Lock()
			matched := capRef.matched
			out := capRef.output
			capRef.mu.Unlock()
			if !matched {
				return capRef.partial(), -1, false, errors.New("命令执行期间远程终端连接断开")
			}
			return out, -1, false, nil
		case <-timer.C:
			return capRef.partial(), -1, true, nil
		case <-ctx.Done():
			return capRef.partial(), -1, true, ctx.Err()
		}
	}
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
