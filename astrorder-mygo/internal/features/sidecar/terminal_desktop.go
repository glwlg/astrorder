//go:build !js

package sidecar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	defaultTermFontSize   float32 = 12.5
	minTermFontSize       float32 = 9.0
	maxTermFontSize       float32 = 24.0
	defaultTermScrollback         = 10 * 1024 * 1024 // 10 MiB
	wsResizeDebounce              = 60 * time.Millisecond
)

type desktopTermTab struct {
	id           string
	label        string
	scopeKey     string
	sessionID    string
	agentID      string
	workspace    string
	connectionID string
	isRemote     bool

	term     *terminal.Terminal
	wsConn   io.ReadWriteCloser
	startSeq uint64
	starting bool
	started  bool
	exited   bool
	exitCode int
	title    string
	dir      string
	loadErr  string
}

type platformTerminalState struct {
	// Active-tab mirrored fields (kept in sync with the active session's selected
	// terminal tab for backward compatibility with existing inspection & unit tests).
	term         *terminal.Terminal
	startSeq     uint64
	starting     bool
	started      bool
	exited       bool
	exitCode     int
	title        string
	workspace    string
	connectionID string
	dir          string
	loadErr      string
	libChecked   bool
	libAvailable bool
	headlessHint string

	// Per-session/workspace isolated multi-tab pool.
	tabs             []*desktopTermTab
	activeTabByScope map[string]string
	lastScopeKey     string
	nextTabNum       uint64
	fontSize         float32
	scrollbackBytes  int

	// Overridable test hooks.
	appReadyFn      func() bool
	hasGhosttyFn    func() (string, bool)
	newTerminalFn   func(opts terminal.Options) (*terminal.Terminal, error)
	closeTerminalFn func(t *terminal.Terminal) error
	runLocalCmdFn   func(ctx context.Context, dir, command string) (string, int, error)
	dialWSConnFn    func(ctx context.Context, cfg wsTerminalDialConfig) (io.ReadWriteCloser, error)
}

func termScopeKey(sessionKey, sessionID, workspace, connectionID string) string {
	return strings.TrimSpace(sessionKey) + "|" + strings.TrimSpace(sessionID) + "|" + strings.TrimSpace(workspace) + "|" + strings.TrimSpace(connectionID)
}

func (p *Panel) termFontSizeLocked() float32 {
	if p.termState.fontSize < minTermFontSize || p.termState.fontSize > maxTermFontSize {
		return defaultTermFontSize
	}
	return p.termState.fontSize
}

func (p *Panel) termScrollbackLocked() int {
	if p.termState.scrollbackBytes <= 0 {
		return defaultTermScrollback
	}
	return p.termState.scrollbackBytes
}

// syncActiveTermMirrorLocked keeps the flat p.termState.* mirror fields aligned
// with the selected tab for scopeKey (or zeroed when scopeKey has no tab).
func (p *Panel) syncActiveTermMirrorLocked(scopeKey string) *desktopTermTab {
	tab := p.activeTermTabForScopeLocked(scopeKey)
	if tab == nil {
		p.termState.term = nil
		p.termState.starting = false
		p.termState.started = false
		p.termState.exited = false
		p.termState.exitCode = 0
		p.termState.title = ""
		p.termState.workspace = ""
		p.termState.connectionID = ""
		p.termState.dir = ""
		return nil
	}
	p.termState.term = tab.term
	p.termState.starting = tab.starting
	p.termState.started = tab.started
	p.termState.exited = tab.exited
	p.termState.exitCode = tab.exitCode
	p.termState.title = tab.title
	p.termState.workspace = tab.workspace
	p.termState.connectionID = tab.connectionID
	p.termState.dir = tab.dir
	if tab.loadErr != "" {
		p.termState.loadErr = tab.loadErr
	}
	return tab
}

func (p *Panel) tabsForScopeLocked(scopeKey string) []*desktopTermTab {
	var out []*desktopTermTab
	for _, t := range p.termState.tabs {
		if t.scopeKey == scopeKey {
			out = append(out, t)
		}
	}
	return out
}

func (p *Panel) activeTermTabForScopeLocked(scopeKey string) *desktopTermTab {
	if p.termState.activeTabByScope != nil {
		if id := p.termState.activeTabByScope[scopeKey]; id != "" {
			for _, t := range p.termState.tabs {
				if t.id == id && t.scopeKey == scopeKey {
					return t
				}
			}
		}
	}
	for _, t := range p.termState.tabs {
		if t.scopeKey == scopeKey {
			if p.termState.activeTabByScope == nil {
				p.termState.activeTabByScope = make(map[string]string)
			}
			p.termState.activeTabByScope[scopeKey] = t.id
			return t
		}
	}
	return nil
}

func (p *Panel) findTermTabLocked(tabID string) *desktopTermTab {
	for _, t := range p.termState.tabs {
		if t.id == tabID {
			return t
		}
	}
	return nil
}

func (p *Panel) isAppReady() bool {
	p.mu.Lock()
	fn := p.termState.appReadyFn
	p.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return mygo.App.IsReady()
}

func (p *Panel) probeGhosttyLib() (string, bool) {
	p.mu.Lock()
	fn := p.termState.hasGhosttyFn
	p.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return hasLocalGhosttyLib()
}

func (p *Panel) closeTerminalInstance(t *terminal.Terminal) {
	if t == nil {
		return
	}
	p.mu.Lock()
	fn := p.termState.closeTerminalFn
	p.mu.Unlock()
	if fn != nil {
		_ = fn(t)
		return
	}
	_ = t.Close()
}

func (p *Panel) closePlatformTerminal() {
	p.mu.Lock()
	p.termState.startSeq++
	var toCloseTerms []*terminal.Terminal
	var toCloseConns []io.ReadWriteCloser
	if p.termState.term != nil {
		toCloseTerms = append(toCloseTerms, p.termState.term)
	}
	for _, tab := range p.termState.tabs {
		tab.startSeq++
		if tab.term != nil && tab.term != p.termState.term {
			toCloseTerms = append(toCloseTerms, tab.term)
		}
		if tab.wsConn != nil {
			toCloseConns = append(toCloseConns, tab.wsConn)
		}
		tab.term = nil
		tab.wsConn = nil
	}
	p.termState.tabs = nil
	p.termState.activeTabByScope = nil
	p.termState.lastScopeKey = ""
	p.termState.term = nil
	p.termState.starting = false
	p.termState.started = false
	p.termState.exited = false
	p.termState.exitCode = 0
	p.termState.title = ""
	p.termState.workspace = ""
	p.termState.connectionID = ""
	p.termState.dir = ""
	p.mu.Unlock()

	for _, t := range toCloseTerms {
		p.closeTerminalInstance(t)
	}
	for _, conn := range toCloseConns {
		_ = conn.Close()
	}
	p.localRev().Notify()
}

func (p *Panel) closeSingleTerminalTab(tabID string) {
	p.mu.Lock()
	idx := -1
	var removed *desktopTermTab
	for i, t := range p.termState.tabs {
		if t.id == tabID {
			idx = i
			removed = t
			break
		}
	}
	if removed == nil {
		p.mu.Unlock()
		return
	}
	removed.startSeq++
	term := removed.term
	wsConn := removed.wsConn
	removed.term = nil
	removed.wsConn = nil
	scopeKey := removed.scopeKey
	p.termState.tabs = append(p.termState.tabs[:idx], p.termState.tabs[idx+1:]...)
	if p.termState.activeTabByScope != nil && p.termState.activeTabByScope[scopeKey] == tabID {
		delete(p.termState.activeTabByScope, scopeKey)
	}
	p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
	p.mu.Unlock()

	if term != nil {
		p.closeTerminalInstance(term)
	}
	if wsConn != nil {
		_ = wsConn.Close()
	}
	p.localRev().Notify()
}

func (p *Panel) refreshPlatformTerminal(snap panelSnapshot) {
	scopeKey := termScopeKey(snap.sessionKey, snap.sessionID, snap.workspace, snap.connectionID)
	p.mu.Lock()
	p.termState.libChecked = false
	p.termState.loadErr = ""
	p.termState.headlessHint = ""
	p.termState.lastScopeKey = scopeKey
	activeTab := p.activeTermTabForScopeLocked(scopeKey)
	tabID := ""
	if activeTab != nil {
		tabID = activeTab.id
		activeTab.loadErr = ""
	}
	p.mu.Unlock()

	if p.isAppReady() {
		_, ok := p.probeGhosttyLib()
		p.mu.Lock()
		p.termState.libChecked = true
		p.termState.libAvailable = ok
		if !ok {
			p.termState.loadErr = fmt.Sprintf("未在本地检测到 %s，已自动切换至本地工作区快速命令模式", ghosttyLibFileName())
		}
		p.mu.Unlock()
		if ok {
			p.startNativeTerminalForSnap(snap, tabID)
			return
		}
	}
	p.localRev().Notify()
}

func ghosttyLibFileName() string {
	switch runtime.GOOS {
	case "windows":
		return "ghostty-vt.dll"
	case "darwin":
		return "libghostty-vt.dylib"
	default:
		return "libghostty-vt.so"
	}
}

// hasLocalGhosttyLib performs a pure local filesystem probe for libghostty-vt
// without triggering any blocking network downloads.
func hasLocalGhosttyLib() (string, bool) {
	if envPath := strings.TrimSpace(os.Getenv("MYGO_GHOSTTY_VT")); envPath != "" {
		if info, err := os.Stat(envPath); err == nil && !info.IsDir() {
			return envPath, true
		}
		return "", false
	}

	name := ghosttyLibFileName()
	var dirs []string
	if mygo.App.IsReady() {
		if resDir, err := mygo.App.Path(mygo.PathResources); err == nil && resDir != "" {
			dirs = append(dirs, resDir)
		}
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, dir := range dirs {
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, true
		}
	}
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		pattern := filepath.Join(cacheDir, "mygo", "natives", "*", name)
		if matches, err := filepath.Glob(pattern); err == nil {
			for _, m := range matches {
				if info, err := os.Stat(m); err == nil && !info.IsDir() {
					return m, true
				}
			}
		}
	}
	return "", false
}

func braunTerminalTheme(dark bool) *terminal.Theme {
	pal := theme.For(dark)
	var base *terminal.Theme
	if dark {
		base = terminal.DarkTheme()
	} else {
		base = terminal.LightTheme()
	}
	cp := *base
	cp.Background = pal.LCDBg
	cp.Foreground = pal.LCDInk
	cp.Cursor = pal.Orange
	cp.CursorText = s.Hex("#FFFFFF")
	return &cp
}

func resolveLocalWorkspaceDir(workspace string) string {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return ""
	}
	if info, err := os.Stat(ws); err == nil && info.IsDir() {
		return ws
	}
	return ""
}

func isWindowsLocalPath(p string) bool {
	return isWindowsDriveOrUNCPath(p)
}

func parseWSLDistro(connectionID string) string {
	cid := strings.TrimSpace(connectionID)
	if len(cid) > 4 && strings.EqualFold(cid[:4], "wsl:") {
		return strings.TrimSpace(cid[4:])
	}
	return ""
}

// buildWorkspaceTerminalOptions constructs native libghostty-vt terminal options
// for the active workspace on the current operating system.
func buildWorkspaceTerminalOptions(workspace, connectionID string) terminal.Options {
	return buildWorkspaceTerminalOptionsForOS(runtime.GOOS, workspace, connectionID, resolveLocalWorkspaceDir)
}

func buildWorkspaceTerminalOptionsForOS(
	goos, workspace, connectionID string,
	resolveDir func(string) string,
) terminal.Options {
	ws := strings.TrimSpace(workspace)
	distro := parseWSLDistro(connectionID)
	isSSH := bridge.IsSSHConnection(connectionID)

	opts := terminal.Options{
		Font:            terminal.Font{Size: defaultTermFontSize},
		Padding:         terminal.Padding{X: 8, Y: 6},
		Theme:           braunTerminalTheme(false),
		DarkTheme:       braunTerminalTheme(true),
		MinimumContrast: 4.5,
		Scrollback:      defaultTermScrollback,
	}

	// Remote SSH targets MUST NOT fall back to local wsl.exe or local shell dirs;
	// startNativeTerminalForSnap attaches opts.Conn via /ws/v1/terminal.
	if isSSH {
		return opts
	}

	if goos == "windows" {
		switch {
		case strings.HasPrefix(ws, "/"):
			if distro != "" {
				opts.Command = []string{"wsl.exe", "-d", distro, "--cd", ws}
			} else {
				opts.Command = []string{"wsl.exe", "--cd", ws}
			}
		case distro != "":
			opts.Command = []string{"wsl.exe", "-d", distro}
		case isWindowsLocalPath(ws):
			opts.Dir = ws
		case ws != "" && resolveDir != nil:
			opts.Dir = resolveDir(ws)
		}
		return opts
	}

	if resolveDir != nil {
		opts.Dir = resolveDir(ws)
	}
	return opts
}

// --- Framed WebSocket Terminal Transport (/ws/v1/terminal?protocol=framed) ---

type wsTerminalDialConfig struct {
	BaseURL      string
	Token        string
	SessionID    string
	AgentID      string
	ConnectionID string
	TerminalID   string
}

func buildWSTerminalURL(cfg wsTerminalDialConfig, after int64) (wsURL, origin string, err error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return "", "", errors.New("后端服务地址未配置，无法建立远端终端连接")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", "", fmt.Errorf("无效的服务地址: %s", base)
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		origin = "http://" + u.Host
		u.Scheme = "ws"
	case "https":
		origin = "https://" + u.Host
		u.Scheme = "wss"
	case "ws":
		origin = "http://" + u.Host
	case "wss":
		origin = "https://" + u.Host
	default:
		return "", "", fmt.Errorf("不支持的服务协议: %s", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/v1/terminal"
	q := url.Values{}
	q.Set("protocol", "framed")
	if sid := strings.TrimSpace(cfg.SessionID); sid != "" {
		q.Set("session_id", sid)
		if aid := strings.TrimSpace(cfg.AgentID); aid != "" {
			q.Set("agent_id", aid)
		}
	} else if cid := strings.TrimSpace(cfg.ConnectionID); cid != "" && !strings.EqualFold(cid, "local") {
		if strings.HasPrefix(strings.ToLower(cid), "wsl:") || strings.HasPrefix(strings.ToLower(cid), "ssh:") {
			q.Set("environment_id", cid)
		} else {
			q.Set("environment_id", "ssh:"+cid)
		}
	}
	if tid := strings.TrimSpace(cfg.TerminalID); tid != "" {
		q.Set("terminal_id", tid)
	}
	if after > 0 {
		q.Set("after", strconv.FormatInt(after, 10))
	}
	u.RawQuery = q.Encode()
	return u.String(), origin, nil
}

type wsTerminalConn struct {
	cfg wsTerminalDialConfig

	ctx    context.Context
	cancel context.CancelFunc

	mu           sync.Mutex
	conn         *websocket.Conn
	closed       bool
	remoteExited bool
	lastSeq      int64
	cols         int
	rows         int
	resizeTimer  *time.Timer
	writeMu      sync.Mutex

	readBuf []byte
}

func dialWSTerminalConn(ctx context.Context, cfg wsTerminalDialConfig) (io.ReadWriteCloser, error) {
	connCtx, cancel := context.WithCancel(context.Background())
	tc := &wsTerminalConn{
		cfg:    cfg,
		ctx:    connCtx,
		cancel: cancel,
		cols:   80,
		rows:   24,
	}
	dialCtx := ctx
	if dialCtx == nil {
		var dCancel context.CancelFunc
		dialCtx, dCancel = context.WithTimeout(connCtx, 12*time.Second)
		defer dCancel()
	}
	if err := tc.dialLocked(dialCtx, 0); err != nil {
		cancel()
		return nil, err
	}
	return tc, nil
}

func (w *wsTerminalConn) dialLocked(ctx context.Context, after int64) error {
	wsURL, origin, err := buildWSTerminalURL(w.cfg, after)
	if err != nil {
		return err
	}
	hdr := make(http.Header)
	if tok := strings.TrimSpace(w.cfg.Token); tok != "" {
		hdr.Set("Authorization", "Bearer "+tok)
	}
	if origin != "" {
		hdr.Set("Origin", origin)
	}
	c, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: hdr,
	})
	if err != nil {
		if resp != nil {
			return fmt.Errorf("远端终端握手失败 (HTTP %d): %w", resp.StatusCode, err)
		}
		return fmt.Errorf("远端终端连接失败: %w", err)
	}
	c.SetReadLimit(4 * 1024 * 1024)
	w.conn = c
	return nil
}

func (w *wsTerminalConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if len(w.readBuf) > 0 {
			n := copy(p, w.readBuf)
			w.readBuf = w.readBuf[n:]
			return n, nil
		}

		w.mu.Lock()
		if w.closed || w.remoteExited {
			w.mu.Unlock()
			return 0, io.EOF
		}
		conn := w.conn
		w.mu.Unlock()

		if conn == nil {
			return 0, io.EOF
		}

		msgType, data, err := conn.Read(w.ctx)
		if err != nil {
			w.mu.Lock()
			closed := w.closed || w.remoteExited
			after := w.lastSeq
			w.mu.Unlock()
			if closed {
				return 0, io.EOF
			}
			// Check if the server closed cleanly (process exited).
			if st := websocket.CloseStatus(err); st == websocket.StatusNormalClosure {
				w.mu.Lock()
				w.remoteExited = true
				w.mu.Unlock()
				return 0, io.EOF
			}
			// Attempt bounded exponential-backoff reconnect with ?after=<lastSeq>.
			if w.tryReconnect(after) {
				w.readBuf = append(w.readBuf, []byte("\r\n\x1b[32m[远端终端已重新连接]\x1b[0m\r\n")...)
				continue
			}
			w.readBuf = append(w.readBuf, []byte("\r\n\x1b[31m[远端终端连接已断开]\x1b[0m\r\n")...)
			w.mu.Lock()
			w.remoteExited = true
			w.mu.Unlock()
			n := copy(p, w.readBuf)
			w.readBuf = w.readBuf[n:]
			return n, nil
		}

		if msgType == websocket.MessageBinary {
			if len(data) == 0 {
				continue
			}
			n := copy(p, data)
			if n < len(data) {
				w.readBuf = append(w.readBuf[:0], data[n:]...)
			}
			return n, nil
		}

		// Text frame in framed protocol carries control/cursor JSON events.
		var ev struct {
			Type                  string `json:"type"`
			Seq                   int64  `json:"seq"`
			ReplayThroughChunkSeq int64  `json:"replay_through_chunk_seq"`
		}
		if json.Unmarshal(data, &ev) == nil {
			switch ev.Type {
			case "opened":
				if ev.ReplayThroughChunkSeq > 0 {
					w.mu.Lock()
					if ev.ReplayThroughChunkSeq > w.lastSeq {
						w.lastSeq = ev.ReplayThroughChunkSeq
					}
					w.mu.Unlock()
				}
				continue
			case "cursor":
				if ev.Seq > 0 {
					w.mu.Lock()
					if ev.Seq > w.lastSeq {
						w.lastSeq = ev.Seq
					}
					w.mu.Unlock()
				}
				continue
			case "exit":
				w.mu.Lock()
				w.remoteExited = true
				w.mu.Unlock()
				return 0, io.EOF
			}
		}
		// Fallback for legacy servers sending plain text output frames.
		if len(data) > 0 {
			n := copy(p, data)
			if n < len(data) {
				w.readBuf = append(w.readBuf[:0], data[n:]...)
			}
			return n, nil
		}
	}
}

func (w *wsTerminalConn) tryReconnect(after int64) bool {
	delays := []time.Duration{
		500 * time.Millisecond,
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
	}
	for _, d := range delays {
		select {
		case <-w.ctx.Done():
			return false
		case <-time.After(d):
		}
		dialCtx, cancel := context.WithTimeout(w.ctx, 8*time.Second)
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			cancel()
			return false
		}
		old := w.conn
		w.conn = nil
		w.mu.Unlock()
		if old != nil {
			_ = old.CloseNow()
		}

		wsURL, origin, err := buildWSTerminalURL(w.cfg, after)
		if err != nil {
			cancel()
			return false
		}
		hdr := make(http.Header)
		if tok := strings.TrimSpace(w.cfg.Token); tok != "" {
			hdr.Set("Authorization", "Bearer "+tok)
		}
		if origin != "" {
			hdr.Set("Origin", origin)
		}
		c, _, dialErr := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		cancel()
		if dialErr != nil {
			continue
		}
		c.SetReadLimit(4 * 1024 * 1024)
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			_ = c.CloseNow()
			return false
		}
		w.conn = c
		cols, rows := w.cols, w.rows
		w.mu.Unlock()
		if cols > 0 && rows > 0 {
			_ = w.sendControl(map[string]any{"type": "resize", "cols": cols, "rows": rows})
		}
		return true
	}
	return false
}

func (w *wsTerminalConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	conn := w.conn
	w.mu.Unlock()
	if conn == nil {
		return 0, io.ErrClosedPipe
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	writeCtx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
	defer cancel()
	// Always send raw terminal stdin as Binary frames so '{'-prefixed input can
	// never be misinterpreted as JSON control frames.
	if err := conn.Write(writeCtx, websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *wsTerminalConn) sendControl(payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	w.mu.Lock()
	conn := w.conn
	closed := w.closed
	w.mu.Unlock()
	if closed || conn == nil {
		return nil
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	writeCtx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
	defer cancel()
	return conn.Write(writeCtx, websocket.MessageText, raw)
}

// Resize implements mygo/plugins/terminal's optional resizeable Conn interface,
// debouncing rapid splitter drags to avoid flooding the remote PTY with SIGWINCH.
func (w *wsTerminalConn) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	first := w.cols == cols && w.rows == rows && w.resizeTimer == nil
	w.cols = cols
	w.rows = rows
	if w.resizeTimer != nil {
		w.resizeTimer.Stop()
	}
	w.resizeTimer = time.AfterFunc(wsResizeDebounce, func() {
		w.mu.Lock()
		c, r := w.cols, w.rows
		closed := w.closed
		w.mu.Unlock()
		if !closed && c > 0 && r > 0 {
			_ = w.sendControl(map[string]any{"type": "resize", "cols": c, "rows": r})
		}
	})
	w.mu.Unlock()
	if first {
		return w.sendControl(map[string]any{"type": "resize", "cols": cols, "rows": rows})
	}
	return nil
}

func (w *wsTerminalConn) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	if w.resizeTimer != nil {
		w.resizeTimer.Stop()
		w.resizeTimer = nil
	}
	conn := w.conn
	w.conn = nil
	w.mu.Unlock()

	if conn != nil {
		// Best-effort explicit close frame so daemon PTY tears down immediately.
		closeCtx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		w.writeMu.Lock()
		_ = conn.Write(closeCtx, websocket.MessageText, []byte(`{"type":"close"}`))
		_ = conn.Close(websocket.StatusNormalClosure, "terminal tab closed")
		w.writeMu.Unlock()
		cancel()
	}
	w.cancel()
	return nil
}

// --- Native Terminal Lifecycle ---

func (p *Panel) startNativeTerminal(workspace, connectionID string) {
	snap := p.snapshot()
	snap.workspace = workspace
	snap.connectionID = connectionID
	scopeKey := termScopeKey(snap.sessionKey, snap.sessionID, snap.workspace, snap.connectionID)
	p.mu.Lock()
	active := p.activeTermTabForScopeLocked(scopeKey)
	tabID := ""
	if active != nil {
		tabID = active.id
	}
	p.mu.Unlock()
	p.startNativeTerminalForSnap(snap, tabID)
}

func (p *Panel) createNewTerminalTab(snap panelSnapshot) {
	p.startNativeTerminalForSnap(snap, "")
}

func (p *Panel) startNativeTerminalForSnap(snap panelSnapshot, reuseTabID string) {
	if !p.isAppReady() {
		p.mu.Lock()
		p.termState.headlessHint = "桌面运行时未就绪，原生 PTY 未启动；可使用下方本地工作区快速命令。"
		p.mu.Unlock()
		p.appendTerminalLog("info", "当前处于无头/预览环境，原生 PTY 未启动；可使用本地工作区快速命令控制台。")
		return
	}

	workspace := snap.workspace
	connectionID := snap.connectionID
	scopeKey := termScopeKey(snap.sessionKey, snap.sessionID, workspace, connectionID)
	isRemote := bridge.IsSSHConnection(connectionID)

	p.mu.Lock()
	var tab *desktopTermTab
	if reuseTabID != "" {
		tab = p.findTermTabLocked(reuseTabID)
	}
	if tab != nil && tab.starting {
		p.mu.Unlock()
		return
	}
	if tab == nil {
		p.termState.nextTabNum++
		num := p.termState.nextTabNum
		tab = &desktopTermTab{
			id:       fmt.Sprintf("term-%d", num),
			label:    fmt.Sprintf("终端 %d", num),
			scopeKey: scopeKey,
		}
		p.termState.tabs = append(p.termState.tabs, tab)
	}
	if p.termState.activeTabByScope == nil {
		p.termState.activeTabByScope = make(map[string]string)
	}
	p.termState.activeTabByScope[scopeKey] = tab.id
	p.termState.lastScopeKey = scopeKey

	p.termState.startSeq++
	tab.startSeq = p.termState.startSeq
	seq := tab.startSeq
	oldTerm := tab.term
	oldConn := tab.wsConn
	newFn := p.termState.newTerminalFn
	dialFn := p.termState.dialWSConnFn
	fontSize := p.termFontSizeLocked()
	scrollback := p.termScrollbackLocked()

	tab.term = nil
	tab.wsConn = nil
	tab.sessionID = snap.sessionID
	tab.agentID = snap.agentID
	tab.workspace = workspace
	tab.connectionID = connectionID
	tab.isRemote = isRemote
	tab.starting = true
	tab.exited = false
	tab.exitCode = 0
	tab.title = ""
	tab.loadErr = ""
	p.termState.loadErr = ""
	p.termState.headlessHint = ""
	p.syncActiveTermMirrorLocked(scopeKey)
	tabID := tab.id
	p.mu.Unlock()

	if oldTerm != nil {
		p.closeTerminalInstance(oldTerm)
	}
	if oldConn != nil {
		_ = oldConn.Close()
	}
	p.localRev().Notify()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				p.mu.Lock()
				if cur := p.findTermTabLocked(tabID); cur != nil && cur.startSeq == seq {
					cur.starting = false
					cur.loadErr = fmt.Sprintf("终端初始化异常已安全拦截: %v", r)
					p.termState.loadErr = cur.loadErr
					p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
				}
				p.mu.Unlock()
				p.localRev().Notify()
			}
		}()

		if _, ok := p.probeGhosttyLib(); !ok {
			p.mu.Lock()
			if cur := p.findTermTabLocked(tabID); cur != nil && cur.startSeq == seq {
				cur.starting = false
				p.termState.libChecked = true
				p.termState.libAvailable = false
				cur.loadErr = fmt.Sprintf("未在本地检测到 %s，已自动切换至本地工作区快速命令模式", ghosttyLibFileName())
				p.termState.loadErr = cur.loadErr
				p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
			}
			p.mu.Unlock()
			p.localRev().Notify()
			return
		}

		opts := buildWorkspaceTerminalOptions(workspace, connectionID)
		opts.Font.Size = fontSize
		opts.MinimumContrast = 4.5
		opts.Scrollback = scrollback

		var wsConn io.ReadWriteCloser
		if isRemote {
			baseURL, token := "", ""
			if p.client != nil {
				baseURL, token = p.client.Endpoint()
			}
			if dialFn == nil {
				dialFn = dialWSTerminalConn
			}
			dialCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			conn, dialErr := dialFn(dialCtx, wsTerminalDialConfig{
				BaseURL:      baseURL,
				Token:        token,
				SessionID:    snap.sessionID,
				AgentID:      snap.agentID,
				ConnectionID: connectionID,
				TerminalID:   tabID,
			})
			cancel()
			if dialErr != nil {
				p.mu.Lock()
				if cur := p.findTermTabLocked(tabID); cur != nil && cur.startSeq == seq {
					cur.starting = false
					cur.loadErr = dialErr.Error()
					p.termState.loadErr = cur.loadErr
					p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
				}
				p.mu.Unlock()
				p.localRev().Notify()
				return
			}
			wsConn = conn
			opts.Conn = wsConn
			opts.Command = nil
			opts.Dir = ""
		} else {
			if opts.Dir != "" && len(opts.Command) == 0 && resolveLocalWorkspaceDir(opts.Dir) == "" {
				opts.Dir = ""
			}
		}

		opts.OnTitle = func(title string) {
			p.mu.Lock()
			if cur := p.findTermTabLocked(tabID); cur != nil && cur.startSeq == seq {
				cur.title = strings.TrimSpace(title)
				p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
			}
			p.mu.Unlock()
			p.localRev().Notify()
		}
		opts.OnDirChange = func(dir string) {
			p.mu.Lock()
			if cur := p.findTermTabLocked(tabID); cur != nil && cur.startSeq == seq {
				cur.dir = strings.TrimSpace(dir)
				p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
			}
			p.mu.Unlock()
			p.localRev().Notify()
		}
		opts.OnExit = func(code int) {
			p.mu.Lock()
			if cur := p.findTermTabLocked(tabID); cur != nil && cur.startSeq == seq {
				cur.exited = true
				cur.exitCode = code
				p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
			}
			p.mu.Unlock()
			p.localRev().Notify()
		}
		opts.OpenLink = func(link string) bool {
			return p.handleTerminalOpenLink(tabID, workspace, link)
		}
		opts.OnZoom = func(z terminal.Zoom) bool {
			p.adjustTerminalFontSize(z)
			return false
		}

		var term *terminal.Terminal
		var err error
		if newFn != nil {
			term, err = newFn(opts)
		} else {
			term, err = terminal.New(opts)
		}
		if err != nil {
			if wsConn != nil {
				_ = wsConn.Close()
			}
			p.mu.Lock()
			if cur := p.findTermTabLocked(tabID); cur != nil && cur.startSeq == seq {
				cur.starting = false
				cur.loadErr = err.Error()
				p.termState.loadErr = cur.loadErr
				p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
			}
			p.mu.Unlock()
			p.localRev().Notify()
			return
		}

		p.mu.Lock()
		cur := p.findTermTabLocked(tabID)
		if cur == nil || cur.startSeq != seq {
			p.mu.Unlock()
			if term != nil {
				p.closeTerminalInstance(term)
			}
			if wsConn != nil {
				_ = wsConn.Close()
			}
			return
		}
		cur.term = term
		cur.wsConn = wsConn
		cur.starting = false
		cur.started = true
		cur.workspace = workspace
		cur.connectionID = connectionID
		cur.dir = opts.Dir
		cur.loadErr = ""
		p.termState.libChecked = true
		p.termState.libAvailable = true
		p.termState.loadErr = ""
		p.syncActiveTermMirrorLocked(p.termState.lastScopeKey)
		p.mu.Unlock()
		p.localRev().Notify()
	}()
}

func (p *Panel) handleTerminalOpenLink(tabID, fallbackWorkspace, rawLink string) bool {
	link := strings.TrimSpace(rawLink)
	if link == "" {
		return false
	}
	lower := strings.ToLower(link)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		_ = bridge.OpenExternal(link, ui.Current())
		return true
	}
	baseDir := strings.TrimSpace(fallbackWorkspace)
	p.mu.Lock()
	if cur := p.findTermTabLocked(tabID); cur != nil {
		if strings.TrimSpace(cur.dir) != "" {
			baseDir = cur.dir
		} else if strings.TrimSpace(cur.workspace) != "" {
			baseDir = cur.workspace
		}
	}
	p.mu.Unlock()

	cleanPath, line, endLine := splitFilePathAndLine(link)
	if cleanPath == "" {
		return false
	}
	if strings.HasPrefix(cleanPath, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cleanPath = filepath.Join(home, cleanPath[2:])
		}
	}
	resolved := resolveFullPath(baseDir, cleanPath)
	if line > 0 {
		p.OpenFileAtLine(resolved, line, endLine)
	} else {
		p.OpenFile(resolved)
	}
	return true
}

func (p *Panel) adjustTerminalFontSize(z terminal.Zoom) {
	p.mu.Lock()
	cur := p.termFontSizeLocked()
	if z.Reset {
		cur = defaultTermFontSize
	} else if z.Steps != 0 {
		cur += float32(z.Steps)
	}
	if cur < minTermFontSize {
		cur = minTermFontSize
	}
	if cur > maxTermFontSize {
		cur = maxTermFontSize
	}
	p.termState.fontSize = cur
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) setTerminalFontSizeStep(delta float32, reset bool) {
	p.mu.Lock()
	cur := p.termFontSizeLocked()
	if reset {
		cur = defaultTermFontSize
	} else {
		cur += delta
	}
	if cur < minTermFontSize {
		cur = minTermFontSize
	}
	if cur > maxTermFontSize {
		cur = maxTermFontSize
	}
	p.termState.fontSize = cur
	var activeTerm *terminal.Terminal
	if tab := p.activeTermTabForScopeLocked(p.termState.lastScopeKey); tab != nil {
		activeTerm = tab.term
	}
	p.mu.Unlock()
	if activeTerm != nil {
		activeTerm.SetFont(terminal.Font{Size: cur})
	}
	p.localRev().Notify()
}

func (p *Panel) setTerminalScrollback(bytes int) {
	if bytes <= 0 {
		bytes = defaultTermScrollback
	}
	p.mu.Lock()
	p.termState.scrollbackBytes = bytes
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) runLocalCommand(workspace, connectionID, command string) {
	command = strings.TrimSpace(command)
	if command == "" {
		return
	}
	if bridge.IsSSHConnection(connectionID) {
		p.appendTerminalLog("err", "当前会话为远端 SSH 工作区，本地快速命令已禁用以防在错误主机执行；请点击「打开终端」连接远端 PTY。")
		return
	}
	p.mu.Lock()
	if p.termCmdRunning {
		p.mu.Unlock()
		return
	}
	p.termCmdRunning = true
	fn := p.termState.runLocalCmdFn
	p.mu.Unlock()

	p.appendTerminalLog("cmd", "$ "+command)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		dir := resolveLocalWorkspaceDir(workspace)
		var out string
		var exitCode int
		var err error
		if fn != nil {
			out, exitCode, err = fn(ctx, dir, command)
		} else {
			out, exitCode, err = execBoundedLocalShell(ctx, workspace, connectionID, command)
		}

		p.mu.Lock()
		p.termCmdRunning = false
		p.mu.Unlock()

		if out != "" {
			p.appendTerminalLog("out", out)
		}
		if err != nil {
			p.appendTerminalLog("err", fmt.Sprintf("命令失败 (exit %d): %v", exitCode, err))
		} else if out == "" {
			p.appendTerminalLog("info", fmt.Sprintf("命令完成 (exit %d)", exitCode))
		}
		p.localRev().Notify()
	}()
}

func execBoundedLocalShell(ctx context.Context, workspace, connectionID, command string) (string, int, error) {
	if bridge.IsSSHConnection(connectionID) {
		return "", -1, errors.New("远端 SSH 工作区不支持本地快速命令")
	}
	ws := strings.TrimSpace(workspace)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		distro := parseWSLDistro(connectionID)
		if strings.HasPrefix(ws, "/") || distro != "" {
			var args []string
			if distro != "" {
				args = append(args, "-d", distro)
			}
			if strings.HasPrefix(ws, "/") {
				args = append(args, "--cd", ws)
			}
			args = append(args, "--", "sh", "-lc", command)
			cmd = exec.CommandContext(ctx, "wsl.exe", args...)
		} else {
			cmd = exec.CommandContext(ctx, "cmd", "/C", command)
			if dir := resolveLocalWorkspaceDir(ws); dir != "" {
				cmd.Dir = dir
			}
		}
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", command)
		if dir := resolveLocalWorkspaceDir(ws); dir != "" {
			cmd.Dir = dir
		}
	}
	configureTermChildProcess(cmd)
	raw, err := cmd.CombinedOutput()
	const maxOut = 64 * 1024
	if len(raw) > maxOut {
		raw = append(raw[:maxOut], []byte("\n... (输出已截断)")...)
	}
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return strings.TrimRight(string(raw), "\r\n"), exitCode, err
}

type desktopTermAutoKey struct {
	sessionKey   string
	sessionID    string
	workspace    string
	connectionID string
	rev          uint64
}

type desktopTermModeKey struct {
	tabID    string
	term     *terminal.Terminal
	starting bool
}

func (p *Panel) renderTerminalTab(c *ui.Context) {
	// Auto-start and isolate native Ghostty PTY per active session scope
	// (sessionKey + sessionID + workspace + connectionID). Never spawns in headless ui.NewTester.
	ui.Watch(func() desktopTermAutoKey {
		sessKey, sessID, sessWS, sessConn := p.trackedSessionMeta()
		return desktopTermAutoKey{
			sessionKey:   sessKey,
			sessionID:    sessID,
			workspace:    sessWS,
			connectionID: sessConn,
			rev:          p.localRev().Sig().Get(),
		}
	}, func(cur, _ desktopTermAutoKey) {
		scopeKey := termScopeKey(cur.sessionKey, cur.sessionID, cur.workspace, cur.connectionID)

		p.mu.Lock()
		scopeSwitched := p.termState.lastScopeKey != scopeKey
		if scopeSwitched {
			p.termState.lastScopeKey = scopeKey
			p.syncActiveTermMirrorLocked(scopeKey)
		}
		activeTab := p.activeTermTabForScopeLocked(scopeKey)
		libChecked := p.termState.libChecked
		libAvailable := p.termState.libAvailable
		globalErr := p.termState.loadErr
		globalStarted := p.termState.started
		globalStarting := p.termState.starting
		p.mu.Unlock()

		if scopeSwitched {
			p.localRev().Bump()
		}

		if !p.isAppReady() {
			return
		}
		if activeTab != nil && (activeTab.term != nil || activeTab.starting || activeTab.started || activeTab.loadErr != "") {
			return
		}
		if activeTab == nil && (globalStarted || globalStarting || (libChecked && !libAvailable) || (!scopeSwitched && globalErr != "")) {
			return
		}
		if !libChecked {
			_, libAvailable = p.probeGhosttyLib()
			p.mu.Lock()
			p.termState.libChecked = true
			p.termState.libAvailable = libAvailable
			if !libAvailable {
				p.termState.loadErr = fmt.Sprintf("未在本地检测到 %s，已自动切换至本地工作区快速命令模式", ghosttyLibFileName())
			}
			p.mu.Unlock()
		}
		if libAvailable {
			snap := p.snapshot()
			p.startNativeTerminalForSnap(snap, "")
		} else {
			p.localRev().Bump()
		}
	})

	modeMemo := ui.NewMemo(func() desktopTermModeKey {
		sessKey, sessID, sessWS, sessConn := p.trackedSessionMeta()
		p.localRev().Track()
		scopeKey := termScopeKey(sessKey, sessID, sessWS, sessConn)
		p.mu.Lock()
		tab := p.activeTermTabForScopeLocked(scopeKey)
		var mk desktopTermModeKey
		if tab != nil {
			mk = desktopTermModeKey{tabID: tab.id, term: tab.term, starting: tab.starting}
		} else {
			mk = desktopTermModeKey{term: p.termState.term, starting: p.termState.starting}
		}
		p.mu.Unlock()
		return mk
	})

	ui.DynamicOn(modeMemo.Get, func(mk desktopTermModeKey) {
		if mk.term != nil {
			p.renderLiveNativeTerminal(mk.tabID, mk.term, c)
			return
		}
		if mk.starting {
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				ui.Column().
					Key("sidecar-terminal-loading").
					Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).
					Children(func() {
						theme.LiveSpinner(pal, 20)
						ui.Text("正在启动工作区终端...").Style(s.FontSize(12.5), s.TextColor(pal.Muted))
					})
			})
			return
		}
		p.renderDesktopTerminalFallback(c)
	})
}

func (p *Panel) renderLiveNativeTerminal(tabID string, term *terminal.Terminal, c *ui.Context) {
	ui.Column().
		Key("sidecar-terminal-live-"+tabID).
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
		Children(func() {
			// Reactive header + multi-tab bar + workspace mismatch / exit banners separated from terminal.View.
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				_ = p.store.ActiveSessionSig().Get()
				p.localRev().Track()

				snap := p.snapshot()
				scopeKey := termScopeKey(snap.sessionKey, snap.sessionID, snap.workspace, snap.connectionID)

				p.mu.Lock()
				tab := p.findTermTabLocked(tabID)
				scopeTabs := p.tabsForScopeLocked(scopeKey)
				fontSize := p.termFontSizeLocked()
				scrollback := p.termScrollbackLocked()
				var (
					title    string
					exited   bool
					exitCode int
					ptyWS    string
					ptyConn  string
					isRemote bool
				)
				if tab != nil {
					title = tab.title
					exited = tab.exited
					exitCode = tab.exitCode
					ptyWS = tab.workspace
					ptyConn = tab.connectionID
					isRemote = tab.isRemote
				} else {
					title = p.termState.title
					exited = p.termState.exited
					exitCode = p.termState.exitCode
					ptyWS = p.termState.workspace
					ptyConn = p.termState.connectionID
					isRemote = bridge.IsSSHConnection(ptyConn)
				}
				p.mu.Unlock()

				// Always display the ACTUAL PTY's workspace (never masquerade an old PTY under a new workspace!).
				wsLabel := strings.TrimSpace(ptyWS)
				if wsLabel == "" {
					wsLabel = strings.TrimSpace(title)
				}
				if wsLabel == "" {
					wsLabel = "工作区终端"
				}
				mismatch := strings.TrimSpace(ptyWS) != strings.TrimSpace(snap.workspace) ||
					strings.TrimSpace(ptyConn) != strings.TrimSpace(snap.connectionID)

				ui.Row().
					Style(s.Height(34), s.Width(s.Fill), s.Padding(0, 8), s.Gap(5), s.Align(s.Center), s.Background(pal.SidebarBg), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						dotCol := pal.Emerald
						if exited {
							dotCol = pal.Amber
						}
						theme.StatusDot(dotCol, 7)

						if isRemote {
							ui.Box().
								Style(s.Padding(1, 5), s.Radius(4), s.Background(pal.BlueSoft), s.NoShrink(true)).
								Children(func() {
									ui.Text("SSH").Style(s.Font("monospace"), s.FontSize(9.5), s.FontWeight(700), s.TextColor(pal.Blue), s.NoWrap(true))
								})
						} else if parseWSLDistro(ptyConn) != "" {
							ui.Box().
								Style(s.Padding(1, 5), s.Radius(4), s.Background(pal.VioletSoft), s.NoShrink(true)).
								Children(func() {
									ui.Text("WSL").Style(s.Font("monospace"), s.FontSize(9.5), s.FontWeight(700), s.TextColor(pal.Violet), s.NoWrap(true))
								})
						}

						pathText := ui.Text(wsLabel).
							Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Ink), s.SingleLine(true), s.Grow(1)).TruncateMiddle()
						if title != "" && title != wsLabel {
							pathText.Tooltip(title)
						}

						// New terminal tab in current workspace
						addBtn := iconKeycapSized(pal, "plus", "新建终端", "在当前工作区新建独立终端标签页", false, 24)
						addBtn.OnClick(func() {
							p.createNewTerminalTab(snap)
						})

						// Font zoom controls (- / 100% / +)
						zoomPct := int((fontSize / defaultTermFontSize) * 100)
						zOut := compactKeycap(pal, "", "A-", "缩小终端字体", false)
						zOut.OnClick(func() { p.setTerminalFontSizeStep(-1.0, false) })
						zReset := compactKeycap(pal, "", fmt.Sprintf("%d%%", zoomPct), "重置终端字号", false)
						zReset.OnClick(func() { p.setTerminalFontSizeStep(0, true) })
						zIn := compactKeycap(pal, "", "A+", "放大终端字体", false)
						zIn.OnClick(func() { p.setTerminalFontSizeStep(1.0, false) })

						clearBtn := iconKeycapSized(pal, "trash", "清屏", "清空终端屏幕", false, 24)
						clearBtn.OnClick(func() {
							term.ClearScreen()
						})

						restartBtn := iconKeycapSized(pal, "refresh", "重启终端", "重新启动当前工作区终端", false, 24)
						restartBtn.OnClick(func() {
							p.startNativeTerminalForSnap(snap, tabID)
						})

						// More menu: copy cd & scrollback capacity setting
						moreBtn := iconKeycapSized(pal, "more-horizontal", "终端选项", "复制 cd 命令与滚回缓冲配置", false, 24)
						moreBtn.PopoverMenuButton(func(m *ui.Menu) {
							if strings.TrimSpace(ptyWS) != "" {
								m.Item("复制 cd 命令").OnClick(func() {
									writeClipboard(c, shellCdCommand(ptyWS))
									p.store.PushToast("已复制 cd 命令", state.ToastSuccess, 2*time.Second)
								})
								m.Separator()
							}
							m.Submenu("滚回缓冲上限", func(sub *ui.Menu) {
								for _, opt := range []struct {
									label string
									bytes int
								}{
									{"2 MB (轻量)", 2 * 1024 * 1024},
									{"10 MB (默认)", 10 * 1024 * 1024},
									{"32 MB (长日志)", 32 * 1024 * 1024},
								} {
									b := opt.bytes
									sub.Item(opt.label).Checked(scrollback == b).OnClick(func() {
										p.setTerminalScrollback(b)
										p.store.PushToast("滚回缓冲已更新（新终端生效）", state.ToastInfo, 2*time.Second)
									})
								}
							})
						}, sidecarPopoverMenuButtonOptions(pal))
					})

				// Multi-terminal sub-tab strip when >= 2 terminal instances exist in this workspace.
				if len(scopeTabs) > 1 {
					ui.Row().
						Key("sidecar-term-subtabs").
						Style(s.Height(28), s.Width(s.Fill), s.Padding(0, 8), s.Gap(4), s.Align(s.Center), s.Background(pal.WellBg), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							for _, st := range scopeTabs {
								tItem := st
								isAct := tItem.id == tabID
								bg := s.Transparent
								border := s.Transparent
								ink := pal.Muted
								if isAct {
									bg = pal.CardBg
									border = pal.BorderStrong
									ink = pal.Ink
								}
								pill := ui.Row().
									Key("term-subtab-"+tItem.id).
									Style(s.Height(22), s.Padding(0, 6), s.Gap(4), s.Align(s.Center), s.Radius(5), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.Cursor(s.CursorPointer), s.NoShrink(true))
								pill.Children(func() {
									lbl := tItem.label
									if tItem.title != "" {
										lbl = tItem.title
									}
									sel := ui.Text(lbl).Style(s.FontSize(11), s.TextColor(ink), s.NoWrap(true))
									sel.OnClick(func() {
										p.mu.Lock()
										if p.termState.activeTabByScope == nil {
											p.termState.activeTabByScope = make(map[string]string)
										}
										p.termState.activeTabByScope[scopeKey] = tItem.id
										p.syncActiveTermMirrorLocked(scopeKey)
										p.mu.Unlock()
										p.localRev().Bump()
									})
									closeSub := ui.Box().
										Style(s.Width(14), s.Height(14), s.Radius(3), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(pal.SelectedBg)), s.Cursor(s.CursorPointer)).
										Label("关闭终端 " + tItem.label)
									closeSub.Children(func() {
										if svg := theme.Icon("x"); svg != nil {
											ui.Icon(svg).Style(s.FontSize(9), s.TextColor(pal.Subtle))
										}
									})
									closeSub.OnClick(func() {
										p.closeSingleTerminalTab(tItem.id)
									})
								})
							}
						})
				}

				if mismatch {
					ui.Row().
						Style(s.Width(s.Fill), s.Padding(5, 10), s.Gap(8), s.Align(s.Center), s.Background(pal.AmberSoft), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Text("当前终端位于旧工作区，非当前会话目录").
								Style(s.FontSize(11.5), s.TextColor(pal.Amber), s.Grow(1))
							swBtn := compactKeycap(pal, "refresh", "切换到当前工作区", "按当前会话工作区重新启动终端", true)
							swBtn.OnClick(func() {
								p.startNativeTerminalForSnap(snap, tabID)
							})
						})
				}

				if exited {
					ui.Row().
						Style(s.Width(s.Fill), s.Padding(5, 10), s.Gap(8), s.Align(s.Center), s.Background(pal.AmberSoft), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Textf("终端进程已退出 (code %d)", exitCode).
								Style(s.FontSize(11.5), s.TextColor(pal.Amber), s.Grow(1))
							relaunch := compactKeycap(pal, "refresh", "重新启动", "重新拉起工作区 Shell", true)
							relaunch.OnClick(func() {
								p.startNativeTerminalForSnap(snap, tabID)
							})
						})
				}
			})

			p.mu.Lock()
			useMockView := p.termState.closeTerminalFn != nil
			p.mu.Unlock()
			if useMockView {
				ui.Box().Key("sidecar-terminal-mock-view-"+tabID).Style(s.Grow(1), s.Width(s.Fill))
			} else {
				terminal.View(term).Style(s.Grow(1), s.Width(s.Fill))
			}
		})
}

func (p *Panel) renderDesktopTerminalFallback(c *ui.Context) {
	ui.Column().
		Key("sidecar-terminal-fallback").
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(12, 12), s.Gap(10)).
		Children(func() {
			// Local/SSH workspace status & launch card (reactive).
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				_ = p.store.ActiveSessionSig().Get()
				p.localRev().Track()

				snap := p.snapshot()
				appReady := p.isAppReady()
				isSSH := bridge.IsSSHConnection(snap.connectionID)
				p.mu.Lock()
				loadErr := p.termState.loadErr
				headlessHint := p.termState.headlessHint
				p.mu.Unlock()

				statusLabel := "按需就绪"
				statusBg := pal.OrangeSoft
				statusInk := pal.Orange
				desc := "原生工作区终端（libghostty-vt）将在桌面运行时自动启动。"
				if isSSH {
					desc = "远端 SSH 工作区终端将通过 /ws/v1/terminal 协议自动接入原生 Ghostty 渲染器。"
				}
				if !appReady {
					if headlessHint != "" {
						statusLabel = "离线回退"
						statusBg = pal.WellBg
						statusInk = pal.Muted
						desc = headlessHint
					} else {
						desc = "原生 GPU 终端仅在桌面运行时自动启动；当前可使用下方本地工作区快速命令。"
					}
				} else if loadErr != "" {
					statusLabel = "快速模式"
					statusBg = pal.AmberSoft
					statusInk = pal.Amber
					desc = loadErr
				}

				ui.Column().
					Style(s.Width(s.Fill), s.Padding(12, 12), s.Gap(8), s.Radius(10), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true)).
					Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Box().
								Style(s.Width(28), s.Height(28), s.Radius(7), s.Background(pal.OrangeSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
								Children(func() {
									if svg := theme.Icon("terminal"); svg != nil {
										ui.Icon(svg).Style(s.FontSize(14), s.TextColor(pal.Orange))
									}
								})

							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
								ui.Text("工作区终端").
									Style(s.FontSize(13), s.FontWeight(650), s.TextColor(pal.Ink), s.SingleLine(true))
								wsLabel := strings.TrimSpace(snap.workspace)
								if wsLabel == "" {
									wsLabel = "默认用户目录"
								}
								ui.Text(wsLabel).
									Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true)).
									TruncateMiddle()
							})

							ui.Box().
								Style(s.Padding(2, 7), s.Radius(99), s.Background(statusBg), s.NoShrink(true)).
								Children(func() {
									ui.Text(statusLabel).
										Style(s.FontSize(10.5), s.FontWeight(650), s.TextColor(statusInk), s.NoWrap(true))
								})
						})

						ui.Text(desc).
							Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(pal.Muted))

						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
							openBtn := compactKeycap(pal, "terminal", "打开终端", "启动原生工作区 PTY 终端", true)
							openBtn.OnClick(func() {
								p.startNativeTerminalForSnap(snap, "")
							})

							if strings.TrimSpace(snap.workspace) != "" {
								copyCd := compactKeycap(pal, "copy", "复制 cd", "复制工作区切换命令到剪贴板", false)
								copyCd.OnClick(func() {
									writeClipboard(c, shellCdCommand(snap.workspace))
									p.store.PushToast("已复制 cd 命令", state.ToastSuccess, 2*time.Second)
								})
							}
						})
					})
			})

			// Minimal local-workspace-only quick command runner fallback (persistent command input).
			p.renderLocalWorkspaceQuickRunner(p.runLocalCommand)
		})
}
