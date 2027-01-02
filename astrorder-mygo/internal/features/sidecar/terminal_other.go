//go:build js

package sidecar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"sync"
	"syscall/js"
	"time"

	"github.com/coder/websocket"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	wasmTermMaxSessions    = 6
	wasmTermDefaultCols    = 80
	wasmTermDefaultRows    = 24
	wasmTermDefaultFont    = float32(12.0)
	wasmTermMinFont        = float32(10.0)
	wasmTermMaxFont        = float32(18.0)
	wasmTermDefaultHistory = 80
)

type wasmTermStatus string

const (
	wasmTermIdle         wasmTermStatus = "idle"
	wasmTermConnecting   wasmTermStatus = "connecting"
	wasmTermConnected    wasmTermStatus = "connected"
	wasmTermDisconnected wasmTermStatus = "disconnected"
	wasmTermExited       wasmTermStatus = "exited"
	wasmTermError        wasmTermStatus = "error"
)

type platformTerminalState struct {
	sessions    map[string]*wasmTermSession
	order       []string
	activeScope string
	fontSize    float32
}

type wasmTermSession struct {
	mu           sync.Mutex
	scopeKey     string
	terminalID   string
	agentID      string
	sessionID    string
	workspace    string
	connectionID string

	status     wasmTermStatus
	statusNote string
	cursorSeq  int64
	cols       int
	rows       int
	sentCols   int
	sentRows   int
	connectGen uint64

	conn   *websocket.Conn
	cancel context.CancelFunc

	screen      bridge.TermScreen
	history     []string
	historyIdx  int
	outputRev   uint64
	scrollState *ui.ScrollState
}

func newWasmTermSession(scopeKey string, snap panelSnapshot) *wasmTermSession {
	sum := sha256.Sum256([]byte("wasm-term\x00" + scopeKey))
	return &wasmTermSession{
		scopeKey:     scopeKey,
		terminalID:   "wt-" + hex.EncodeToString(sum[:8]),
		agentID:      strings.TrimSpace(snap.agentID),
		sessionID:    strings.TrimSpace(snap.sessionID),
		workspace:    strings.TrimSpace(snap.workspace),
		connectionID: strings.TrimSpace(snap.connectionID),
		status:       wasmTermIdle,
		cols:         wasmTermDefaultCols,
		rows:         wasmTermDefaultRows,
		historyIdx:   -1,
		scrollState:  ui.NewScrollState(),
	}
}

func wasmTermScopeKey(snap panelSnapshot) string {
	return strings.TrimSpace(snap.agentID) + "\x00" +
		strings.TrimSpace(snap.sessionID) + "\x00" +
		strings.TrimSpace(snap.workspace) + "\x00" +
		strings.TrimSpace(snap.connectionID)
}

func wasmTermTargetBadge(connID string) string {
	c := strings.TrimSpace(connID)
	if c == "" || strings.EqualFold(c, "local") {
		return "本地 PTY"
	}
	if strings.HasPrefix(strings.ToLower(c), "wsl:") {
		return "WSL"
	}
	return "远端 SSH"
}

func browserOriginForWasmTerm() string {
	defer func() { _ = recover() }()
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return ""
	}
	if o := loc.Get("origin"); o.Type() == js.TypeString {
		return strings.TrimRight(strings.TrimSpace(o.String()), "/")
	}
	return ""
}

// --- Panel terminal lifecycle methods (exact platform signature parity) ---

func (p *Panel) ensureWasmTermSession(snap panelSnapshot) *wasmTermSession {
	scope := wasmTermScopeKey(snap)
	p.mu.Lock()
	if p.termState.sessions == nil {
		p.termState.sessions = make(map[string]*wasmTermSession)
	}
	if p.termState.fontSize <= 0 {
		p.termState.fontSize = wasmTermDefaultFont
	}
	p.termState.activeScope = scope
	sess := p.termState.sessions[scope]
	var evicted *wasmTermSession
	if sess == nil {
		sess = newWasmTermSession(scope, snap)
		p.termState.sessions[scope] = sess
		p.termState.order = append(p.termState.order, scope)
		if len(p.termState.order) > wasmTermMaxSessions {
			oldKey := p.termState.order[0]
			p.termState.order = p.termState.order[1:]
			evicted = p.termState.sessions[oldKey]
			delete(p.termState.sessions, oldKey)
		}
	}
	p.mu.Unlock()

	if evicted != nil {
		evicted.disconnect(true)
	}
	return sess
}

func (p *Panel) currentWasmTermSession(snap panelSnapshot) *wasmTermSession {
	return p.ensureWasmTermSession(snap)
}

func (p *Panel) closePlatformTerminal() {
	p.mu.Lock()
	var list []*wasmTermSession
	for _, sess := range p.termState.sessions {
		list = append(list, sess)
	}
	p.termState.sessions = nil
	p.termState.order = nil
	p.termState.activeScope = ""
	p.mu.Unlock()

	for _, sess := range list {
		sess.disconnect(true)
	}
	p.localRev().Notify()
}

func (p *Panel) refreshPlatformTerminal(snap panelSnapshot) {
	sess := p.ensureWasmTermSession(snap)
	p.connectWasmTermSession(sess, true)
	p.localRev().Notify()
}

func (s *wasmTermSession) disconnect(sendClose bool) {
	s.mu.Lock()
	s.connectGen++
	conn := s.conn
	cancel := s.cancel
	s.conn = nil
	s.cancel = nil
	if s.status == wasmTermConnected || s.status == wasmTermConnecting {
		s.status = wasmTermDisconnected
	}
	s.mu.Unlock()

	if sendClose && conn != nil {
		go func(c *websocket.Conn) {
			wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer wcancel()
			_ = c.Write(wctx, websocket.MessageText, []byte(`{"type":"close"}`))
			_ = c.Close(websocket.StatusNormalClosure, "terminal closed")
		}(conn)
	} else if conn != nil {
		_ = conn.CloseNow()
	}
	if cancel != nil {
		cancel()
	}
}

func (p *Panel) buildTerminalWSURL(ctx context.Context, sess *wasmTermSession, afterSeq int64) (string, error) {
	if p.client == nil {
		return "", fmt.Errorf("未配置后端服务地址")
	}
	base, tok := p.client.Endpoint()
	if strings.TrimSpace(base) == "" {
		base = browserOriginForWasmTerm()
	}
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("无效的后端地址 %q", base)
	}
	if strings.EqualFold(u.Scheme, "https") {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/v1/terminal"

	q := u.Query()
	q.Set("protocol", "framed")
	if sess.terminalID != "" {
		q.Set("terminal_id", sess.terminalID)
	}
	if sess.sessionID != "" {
		q.Set("session_id", sess.sessionID)
		if sess.agentID != "" {
			q.Set("agent_id", sess.agentID)
		}
	} else if sess.connectionID != "" && !strings.EqualFold(sess.connectionID, "local") {
		q.Set("environment_id", sess.connectionID)
	}
	if afterSeq > 0 {
		q.Set("after", fmt.Sprintf("%d", afterSeq))
	}
	// Never place a long-lived bearer token into browser WS URL query strings;
	// exchange for a short-lived single-use ws-ticket first.
	if tok != "" {
		tCtx, tCancel := context.WithTimeout(ctx, 4*time.Second)
		ticket, tErr := p.client.IssueWSTicket(tCtx)
		tCancel()
		if tErr != nil || ticket == "" {
			return "", fmt.Errorf("获取终端 WS 票据失败: %v", tErr)
		}
		q.Set("ticket", ticket)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (p *Panel) connectWasmTermSession(sess *wasmTermSession, resetCursor bool) {
	if p == nil || sess == nil {
		return
	}
	if p.client == nil {
		sess.mu.Lock()
		sess.status = wasmTermError
		sess.statusNote = "后端客户端未就绪，无法建立终端连接"
		sess.mu.Unlock()
		p.localRev().Notify()
		return
	}

	sess.mu.Lock()
	oldConn := sess.conn
	oldCancel := sess.cancel
	sess.connectGen++
	gen := sess.connectGen
	sess.conn = nil
	ctx, cancel := context.WithCancel(context.Background())
	sess.cancel = cancel
	sess.status = wasmTermConnecting
	sess.statusNote = "正在连接后端交互终端…"
	if resetCursor {
		sess.cursorSeq = 0
	}
	afterSeq := sess.cursorSeq
	cols := sess.cols
	rows := sess.rows
	wsLabel := sess.workspace
	sess.mu.Unlock()

	if oldConn != nil {
		_ = oldConn.CloseNow()
	}
	if oldCancel != nil {
		oldCancel()
	}
	p.localRev().Notify()

	go func() {
		defer cancel()
		wsURL, err := p.buildTerminalWSURL(ctx, sess, afterSeq)
		if err != nil {
			sess.mu.Lock()
			if sess.connectGen == gen {
				sess.status = wasmTermError
				sess.statusNote = err.Error()
				sess.screen.AppendInfo("[连接失败] " + err.Error())
				sess.outputRev++
			}
			sess.mu.Unlock()
			p.localRev().Notify()
			return
		}

		dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
		conn, _, err := websocket.Dial(dialCtx, wsURL, nil)
		dialCancel()
		if err != nil {
			sess.mu.Lock()
			if sess.connectGen == gen {
				sess.status = wasmTermError
				sess.statusNote = "无法连接 /ws/v1/terminal：" + err.Error()
				sess.screen.AppendInfo("[终端未连接] " + err.Error())
				sess.outputRev++
			}
			sess.mu.Unlock()
			p.localRev().Notify()
			return
		}
		conn.SetReadLimit(4 * 1024 * 1024)

		sess.mu.Lock()
		if sess.connectGen != gen {
			sess.mu.Unlock()
			_ = conn.CloseNow()
			return
		}
		sess.conn = conn
		sess.status = wasmTermConnected
		sess.statusNote = wsLabel
		sess.sentCols = 0
		sess.sentRows = 0
		sess.mu.Unlock()
		p.localRev().Notify()

		// Immediately sync viewport dimensions to daemon PTY.
		p.sendWasmTermResize(sess, cols, rows)

		// Read loop: handles both protocol=framed (Binary PTY + Text JSON control)
		// and legacy text PTY streams seamlessly.
		for {
			msgType, data, readErr := conn.Read(ctx)
			if readErr != nil {
				sess.mu.Lock()
				if sess.connectGen == gen {
					sess.conn = nil
					if sess.status != wasmTermExited {
						if ctx.Err() != nil {
							sess.status = wasmTermDisconnected
							sess.statusNote = "连接已关闭"
						} else {
							sess.status = wasmTermDisconnected
							sess.statusNote = "终端连接已断开，点击「重连」恢复"
							sess.screen.AppendInfo("[终端连接已断开]")
							sess.outputRev++
						}
					}
				}
				sess.mu.Unlock()
				p.localRev().Notify()
				return
			}

			if msgType == websocket.MessageText && applyWasmTermControlFrame(sess, data) {
				p.localRev().Notify()
				continue
			}

			sess.mu.Lock()
			if sess.connectGen == gen {
				sess.screen.WriteBytes(data)
				sess.outputRev++
			}
			sess.mu.Unlock()
			p.localRev().Notify()
		}
	}()
}

func applyWasmTermControlFrame(sess *wasmTermSession, data []byte) bool {
	ev, ok := bridge.ParseTermControlEvent(data)
	if !ok {
		return false
	}
	sess.mu.Lock()
	switch ev.Type {
	case "opened":
		if ev.ReplayThroughChunkSeq > sess.cursorSeq {
			sess.cursorSeq = ev.ReplayThroughChunkSeq
		}
		sess.status = wasmTermConnected
	case "cursor":
		if ev.Seq > sess.cursorSeq {
			sess.cursorSeq = ev.Seq
		}
	case "exit":
		sess.status = wasmTermExited
		note := strings.TrimSpace(ev.Reason)
		if note == "" {
			note = "终端进程已退出"
		}
		sess.statusNote = note
		sess.screen.AppendInfo("[" + note + "]")
		sess.outputRev++
	}
	sess.mu.Unlock()
	return true
}

func (p *Panel) sendWasmTermInput(sess *wasmTermSession, raw []byte) {
	if sess == nil || len(raw) == 0 {
		return
	}
	sess.mu.Lock()
	conn := sess.conn
	st := sess.status
	sess.mu.Unlock()
	if conn == nil || st != wasmTermConnected {
		p.store.PushToast("终端未连接，请先点击「重连」", state.ToastWarning, 2400*time.Millisecond)
		return
	}
	payload := append([]byte(nil), raw...)
	go func() {
		wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Always send PTY stdin as Binary frame so JSON-like text (e.g. {"type":"close"})
		// is never misinterpreted as a control frame by relay.go.
		if err := conn.Write(wctx, websocket.MessageBinary, payload); err != nil {
			p.store.PushToast("终端发送失败: "+err.Error(), state.ToastError, 3*time.Second)
		}
	}()
}

func (p *Panel) sendWasmTermControl(sess *wasmTermSession, msg any) {
	if sess == nil {
		return
	}
	sess.mu.Lock()
	conn := sess.conn
	st := sess.status
	sess.mu.Unlock()
	if conn == nil || st != wasmTermConnected {
		return
	}
	encoded, err := json.Marshal(msg)
	if err != nil {
		return
	}
	go func() {
		wctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = conn.Write(wctx, websocket.MessageText, encoded)
	}()
}

func (p *Panel) sendWasmTermResize(sess *wasmTermSession, cols, rows int) {
	if sess == nil || cols <= 0 || rows <= 0 {
		return
	}
	sess.mu.Lock()
	if sess.cols == cols && sess.rows == rows && sess.sentCols == cols && sess.sentRows == rows {
		sess.mu.Unlock()
		return
	}
	sess.cols = cols
	sess.rows = rows
	conn := sess.conn
	connected := conn != nil && sess.status == wasmTermConnected
	if connected {
		sess.sentCols = cols
		sess.sentRows = rows
	}
	sess.mu.Unlock()

	if connected {
		p.sendWasmTermControl(sess, map[string]any{
			"type": "resize",
			"cols": cols,
			"rows": rows,
		})
	}
}

func (p *Panel) wasmTermFontSize() float32 {
	p.mu.Lock()
	fs := p.termState.fontSize
	if fs <= 0 {
		fs = wasmTermDefaultFont
		p.termState.fontSize = fs
	}
	p.mu.Unlock()
	return fs
}

func (p *Panel) adjustWasmTermFontSize(delta float32) {
	p.mu.Lock()
	fs := p.termState.fontSize
	if fs <= 0 {
		fs = wasmTermDefaultFont
	}
	fs += delta
	if fs < wasmTermMinFont {
		fs = wasmTermMinFont
	}
	if fs > wasmTermMaxFont {
		fs = wasmTermMaxFont
	}
	p.termState.fontSize = fs
	p.mu.Unlock()
	p.localRev().Bump()
}

// --- Render Interactive WASM Sidecar Terminal ---

func (p *Panel) renderTerminalTab(c *ui.Context) {
	// Automatically switch & lazily connect the isolated terminal session whenever
	// the active session / workspace / connection changes.
	ui.Watch(func() string {
		_ = p.store.ActiveSessionSig().Get()
		return wasmTermScopeKey(p.snapshot())
	}, func(_, _ string) {
		snap := p.snapshot()
		sess := p.ensureWasmTermSession(snap)
		sess.mu.Lock()
		needConnect := sess.status == wasmTermIdle && p.client != nil
		sess.mu.Unlock()
		if needConnect {
			p.connectWasmTermSession(sess, false)
		}
		p.localRev().Notify()
	})

	// Auto-scroll to bottom when new terminal output arrives (outside Dynamic render).
	ui.Watch(func() uint64 {
		_ = p.store.ActiveSessionSig().Get()
		p.localRev().Track()
		sess := p.currentWasmTermSession(p.snapshot())
		sess.mu.Lock()
		rev := sess.outputRev
		sess.mu.Unlock()
		return rev
	}, func(rev, prev uint64) {
		if rev == 0 || rev == prev {
			return
		}
		sess := p.currentWasmTermSession(p.snapshot())
		sess.mu.Lock()
		scrollSt := sess.scrollState
		sess.mu.Unlock()
		if scrollSt != nil {
			maxY := scrollSt.MaxY()
			if maxY > 0 && (maxY-scrollSt.Y() < 160 || scrollSt.Y() == 0) {
				scrollSt.ScrollTo(0, maxY)
			}
		}
	})

	submitCommand := func() {
		snap := p.snapshot()
		sess := p.currentWasmTermSession(snap)
		rawCmd := p.termCmdInputSig().Peek()
		trimmed := strings.TrimSpace(rawCmd)
		p.termCmdInputSig().Set("")

		sess.mu.Lock()
		if trimmed != "" {
			if len(sess.history) == 0 || sess.history[len(sess.history)-1] != trimmed {
				sess.history = append(sess.history, trimmed)
				if len(sess.history) > wasmTermDefaultHistory {
					sess.history = append([]string(nil), sess.history[len(sess.history)-wasmTermDefaultHistory:]...)
				}
			}
		}
		sess.historyIdx = -1
		st := sess.status
		sess.mu.Unlock()

		if st != wasmTermConnected {
			p.connectWasmTermSession(sess, false)
			return
		}
		p.sendWasmTermInput(sess, []byte(rawCmd+"\r"))
	}

	lcdBgFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).LCDBg }
	borderStrongFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).BorderStrong }
	cardBgFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).CardBg }
	borderFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Border }
	orangeFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Orange }
	inkFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Ink }
	subtleFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Subtle }

	ui.Column().
		Key("sidecar-terminal-wasm").
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(8, 10), s.Gap(8)).
		Children(func() {
			// 1. Reactive Braun ET66 terminal status & control header.
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				_ = p.store.ActiveSessionSig().Get()
				p.localRev().Track()

				snap := p.snapshot()
				sess := p.currentWasmTermSession(snap)
				sess.mu.Lock()
				st := sess.status
				note := sess.statusNote
				cols := sess.cols
				rows := sess.rows
				title := sess.screen.Title()
				sess.mu.Unlock()

				ws := strings.TrimSpace(snap.workspace)
				targetBadge := wasmTermTargetBadge(snap.connectionID)

				statusText := "未连接"
				statusBg := pal.WellBg
				statusInk := pal.Muted
				dotColor := pal.Subtle
				switch st {
				case wasmTermConnected:
					statusText = "在线"
					statusBg = pal.EmeraldSoft
					statusInk = pal.Emerald
					dotColor = pal.Emerald
				case wasmTermConnecting:
					statusText = "连接中…"
					statusBg = pal.OrangeSoft
					statusInk = pal.Orange
					dotColor = pal.Orange
				case wasmTermExited:
					statusText = "已退出"
					statusBg = pal.AmberSoft
					statusInk = pal.Amber
					dotColor = pal.Amber
				case wasmTermError:
					statusText = "连接失败"
					statusBg = pal.RedSoft
					statusInk = pal.Red
					dotColor = pal.Red
				case wasmTermDisconnected:
					statusText = "已断开"
					statusBg = pal.WellBg
					statusInk = pal.Muted
					dotColor = pal.Amber
				}

				ui.Column().
					Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(6), s.Radius(9), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true)).
					Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Box().
								Style(s.Width(24), s.Height(24), s.Radius(6), s.Background(pal.OrangeSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
								Children(func() {
									if svg := theme.Icon("terminal"); svg != nil {
										ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Orange))
									}
								})

							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
								hdrTitle := "工作区终端"
								if title != "" {
									hdrTitle = title
								}
								ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
									ui.Text(hdrTitle).
										Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
									ui.Box().
										Style(s.Padding(1, 5), s.Radius(4), s.Background(pal.BlueSoft), s.NoShrink(true)).
										Children(func() {
											ui.Text(targetBadge).Style(s.FontSize(9.5), s.FontWeight(650), s.TextColor(pal.Blue), s.NoWrap(true))
										})
								})
								wsSub := ws
								if wsSub == "" {
									wsSub = "默认工作区"
								}
								ui.Text(wsSub).
									Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Muted), s.SingleLine(true)).
									TruncateMiddle()
							})

							ui.Row().
								Style(s.Padding(2, 7), s.Gap(4), s.Align(s.Center), s.Radius(99), s.Background(statusBg), s.NoShrink(true)).
								Children(func() {
									theme.StatusDot(dotColor, 5.5)
									ui.Text(statusText).Style(s.FontSize(10.5), s.FontWeight(650), s.TextColor(statusInk), s.NoWrap(true))
								})
						})

						// Action toolbar: Ctrl+C, Clear, Reconnect, Size, Font -/+, Copy cd
						ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center), s.Wrap(true)).Children(func() {
							intBtn := compactKeycap(pal, "x-circle", "Ctrl+C", "向当前终端进程发送中断信号 (SIGINT)", false)
							intBtn.OnClick(func() {
								p.sendWasmTermControl(sess, map[string]any{"type": "interrupt"})
								p.sendWasmTermInput(sess, []byte{0x03})
							})

							clearBtn := compactKeycap(pal, "trash", "清屏", "清空终端屏幕输出", false)
							clearBtn.OnClick(func() {
								sess.mu.Lock()
								sess.screen.Clear()
								sess.outputRev++
								sess.mu.Unlock()
								p.localRev().Bump()
							})

							reconnLabel := "重连"
							if st == wasmTermIdle || st == wasmTermDisconnected || st == wasmTermError || st == wasmTermExited {
								reconnLabel = "连接"
							}
							reconnBtn := compactKeycap(pal, "refresh", reconnLabel, "重新连接当前会话工作区终端", st != wasmTermConnected)
							reconnBtn.OnClick(func() {
								p.connectWasmTermSession(sess, st == wasmTermExited)
							})

							if ws != "" {
								copyCd := compactKeycap(pal, "copy", "复制 cd", "复制工作区切换命令到剪贴板", false)
								copyCd.OnClick(func() {
									if err := bridge.WriteClipboardText(shellCdCommand(ws)); err != nil {
										p.store.PushToast("复制失败: "+err.Error(), state.ToastWarning, 2500*time.Millisecond)
									} else {
										p.store.PushToast("已复制 cd 命令", state.ToastSuccess, 2*time.Second)
									}
								})
							}

							ui.Box().Style(s.Grow(1))

							ui.Text(fmt.Sprintf("%d×%d", cols, rows)).
								Style(s.Font("monospace"), s.FontSize(10), s.TextColor(pal.Subtle), s.NoWrap(true))

							zOut := iconKeycapSized(pal, "minus", "缩小字号", "缩小终端字号", false, 22)
							zOut.OnClick(func() { p.adjustWasmTermFontSize(-1) })
							zIn := iconKeycapSized(pal, "plus", "放大字号", "放大终端字号", false, 22)
							zIn.OnClick(func() { p.adjustWasmTermFontSize(1) })
						})

						if (st == wasmTermError || st == wasmTermExited) && note != "" {
							ui.Text(note).
								Style(s.FontSize(11), s.TextColor(pal.Red), s.LineHeight(1.35))
						}
					})
			})

			// 2. Interactive Braun dark LCD scrollable terminal viewport with live resize tracking.
			ui.Column().
				Key("sidecar-terminal-wasm-lcd").
				Style(
					s.Grow(1), s.Width(s.Fill), s.MinHeight(120),
					s.Radius(9), s.Background(lcdBgFn),
					s.BorderWidth(1), s.BorderColor(borderStrongFn),
					s.Overflow(s.Clip),
				).
				Draw(func(_ *ui.Painter, r ui.Rect) {
					if r.W <= 24 || r.H <= 20 {
						return
					}
					fs := p.wasmTermFontSize()
					charW := float64(fs) * 0.62
					lineH := float64(fs) * 1.42
					cols := int(math.Floor(float64(r.W-24) / charW))
					rows := int(math.Floor(float64(r.H-20) / lineH))
					if cols < 40 {
						cols = 40
					} else if cols > 220 {
						cols = 220
					}
					if rows < 12 {
						rows = 12
					} else if rows > 80 {
						rows = 80
					}
					p.mu.Lock()
					sess := p.termState.sessions[p.termState.activeScope]
					p.mu.Unlock()
					if sess != nil {
						p.sendWasmTermResize(sess, cols, rows)
					}
				}).
				Children(func() {
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						_ = p.store.ActiveSessionSig().Get()
						p.localRev().Track()

						snap := p.snapshot()
						sess := p.currentWasmTermSession(snap)
						fs := p.wasmTermFontSize()

						sess.mu.Lock()
						lines, _ := sess.screen.SnapshotLines()
						st := sess.status
						scrollSt := sess.scrollState
						sess.mu.Unlock()

						sv := ui.ScrollView().
							Key("sidecar-terminal-wasm-scroll-"+sess.terminalID).
							Style(s.Grow(1), s.Width(s.Fill))
						if scrollSt != nil {
							sv.TrackScroll(scrollSt)
						}
						sv.Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(1)).Children(func() {
								if len(lines) == 1 && lines[0] == "" {
									hint := "正在等待终端输出…"
									if st == wasmTermConnected {
										hint = "终端已就绪 — 在下方输入命令按回车发送（支持 Ctrl+C / Tab / 上下历史）。"
									} else if st == wasmTermError || st == wasmTermDisconnected {
										hint = "终端未连接，请点击上方「连接 / 重连」按钮建立会话 PTY。"
									}
									ui.Text(hint).
										Style(s.Font("monospace"), s.FontSize(fs), s.TextColor(pal.LCDMuted))
									return
								}
								for idx, ln := range lines {
									display := ln
									if idx == len(lines)-1 && st == wasmTermConnected {
										display = ln + "▋"
									}
									if display == "" {
										display = " "
									}
									ui.Text(display).
										Key(fmt.Sprintf("wtln-%s-%d", sess.terminalID, idx)).
										Style(s.Font("monospace"), s.FontSize(fs), s.LineHeight(1.42), s.TextColor(pal.LCDInk)).
										Selectable()
								}
							})
						})
					})
				})

			// 3. Persistent interactive stdin command row (keeps focus while typing!).
			ui.Row().
				Key("sidecar-terminal-wasm-input-row").
				Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.NoShrink(true)).
				Children(func() {
					ui.Row().
						Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.Radius(8), s.Background(cardBgFn), s.BorderWidth(1), s.BorderColor(borderFn)).
						Children(func() {
							ui.Text("$").Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(700), s.TextColor(orangeFn), s.NoWrap(true))
							in := ui.TextInputBase(p.termCmdInputSig()).
								Placeholder("输入终端命令按 Enter 执行（↑/↓ 历史，Ctrl+C 中断）…").
								OnSubmit(func() {
									submitCommand()
								}).
								OnTextKey(func(k ui.TextKey) bool {
									snap := p.snapshot()
									sess := p.currentWasmTermSession(snap)
									if k.Key == ui.KeyC && k.Mods == ui.Ctrl && strings.TrimSpace(k.Text()) == "" {
										p.sendWasmTermControl(sess, map[string]any{"type": "interrupt"})
										p.sendWasmTermInput(sess, []byte{0x03})
										return true
									}
									if k.Key == ui.KeyD && k.Mods == ui.Ctrl && strings.TrimSpace(k.Text()) == "" {
										p.sendWasmTermInput(sess, []byte{0x04})
										return true
									}
									if k.Key == ui.KeyTab && k.Mods == 0 {
										cur := k.Text()
										p.sendWasmTermInput(sess, []byte(cur+"\t"))
										p.termCmdInputSig().Set("")
										k.SetText("")
										return true
									}
									if k.Key == ui.KeyUp && k.Mods == 0 {
										sess.mu.Lock()
										n := len(sess.history)
										var next string
										if n > 0 {
											if sess.historyIdx < 0 {
												sess.historyIdx = n - 1
											} else if sess.historyIdx > 0 {
												sess.historyIdx--
											}
											next = sess.history[sess.historyIdx]
										}
										sess.mu.Unlock()
										if next != "" {
											p.termCmdInputSig().Set(next)
											k.SetText(next)
											return true
										}
									}
									if k.Key == ui.KeyDown && k.Mods == 0 {
										sess.mu.Lock()
										n := len(sess.history)
										var next string
										changed := false
										if n > 0 && sess.historyIdx >= 0 {
											if sess.historyIdx < n-1 {
												sess.historyIdx++
												next = sess.history[sess.historyIdx]
											} else {
												sess.historyIdx = -1
												next = ""
											}
											changed = true
										}
										sess.mu.Unlock()
										if changed {
											p.termCmdInputSig().Set(next)
											k.SetText(next)
											return true
										}
									}
									return false
								}).
								Style(s.Grow(1), s.Font("monospace"), s.FontSize(12), s.TextColor(inkFn), s.PlaceholderColor(subtleFn)).
								Label("输入工作区终端命令")
							_ = in
						})

					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						p.localRev().Track()
						snap := p.snapshot()
						sess := p.currentWasmTermSession(snap)
						sess.mu.Lock()
						connected := sess.status == wasmTermConnected
						sess.mu.Unlock()

						sendLabel := "发送"
						if !connected {
							sendLabel = "连接"
						}
						sendBtn := compactKeycap(pal, "send", sendLabel, "发送命令到终端 (Enter)", connected)
						sendBtn.OnClick(func() {
							submitCommand()
						})
					})
				})
		})
}
