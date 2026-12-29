//go:build !js

package ops

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coder/websocket"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

type bastionLiveTerminal struct {
	sessionID string
	conn      *bastionWSConn
	term      *terminal.Terminal
	starting  bool
	connected bool
	exited    bool
	err       string
	title     string
}

type bastionTerminalManager struct {
	lives        map[string]*bastionLiveTerminal
	libChecked   bool
	libAvailable bool
	libErr       string
	appReadyFn   func() bool
}

func bastionWSDialOptions(origin, token string) *websocket.DialOptions {
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return &websocket.DialOptions{
		HTTPClient: &http.Client{
			Transport: netproxy.Transport().Clone(),
		},
		HTTPHeader: h,
	}
}

func bastionWSOriginFallback() string {
	return ""
}

func bastionGhosttyLibFileName() string {
	switch runtime.GOOS {
	case "windows":
		return "ghostty-vt.dll"
	case "darwin":
		return "libghostty-vt.dylib"
	default:
		return "libghostty-vt.so"
	}
}

// hasLocalBastionGhosttyLib performs a pure local filesystem probe for
// libghostty-vt without triggering any blocking network downloads.
func hasLocalBastionGhosttyLib() (string, bool) {
	if envPath := strings.TrimSpace(os.Getenv("MYGO_GHOSTTY_VT")); envPath != "" {
		if info, err := os.Stat(envPath); err == nil && !info.IsDir() {
			return envPath, true
		}
		return "", false
	}

	name := bastionGhosttyLibFileName()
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

// bastionTerminalTheme returns the dark Bastion SSH terminal palette matching
// plugins/official/bastion-ssh/src/BastionTerminalPanel.tsx 1:1.
func bastionTerminalTheme(dark bool) *terminal.Theme {
	base := terminal.DarkTheme()
	cp := *base
	if dark {
		cp.Background = ui.Hex("#0B0E12")
	} else {
		cp.Background = ui.Hex("#101418")
	}
	cp.Foreground = ui.Hex("#E6EDF3")
	cp.Cursor = ui.Hex("#2DD4BF")
	cp.CursorText = ui.Hex("#101418")
	return &cp
}

func (p *Page) bastionIsAppReady() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	fn := p.bastion.termMgr.appReadyFn
	p.mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return mygo.App.IsReady()
}

func (p *Page) bastionEnsureTerminal(sessionID string, isOnline bool, svc ui.Services) {
	if p == nil || p.client == nil || strings.TrimSpace(sessionID) == "" || !isOnline {
		return
	}
	if !p.bastionIsAppReady() {
		return
	}

	p.mu.RLock()
	needProbe := !p.bastion.termMgr.libChecked
	p.mu.RUnlock()
	var probedAvail bool
	if needProbe {
		_, probedAvail = hasLocalBastionGhosttyLib()
	}

	p.mu.Lock()
	if p.bastion.termMgr.lives == nil {
		p.bastion.termMgr.lives = make(map[string]*bastionLiveTerminal)
	}
	if !p.bastion.termMgr.libChecked {
		p.bastion.termMgr.libChecked = true
		p.bastion.termMgr.libAvailable = probedAvail
		if !probedAvail {
			p.bastion.termMgr.libErr = "需部署 ghostty-vt.dll 以启用原生交互终端"
		}
	}
	if !p.bastion.termMgr.libAvailable {
		p.mu.Unlock()
		return
	}
	if existing := p.bastion.termMgr.lives[sessionID]; existing != nil {
		p.mu.Unlock()
		return
	}
	live := &bastionLiveTerminal{
		sessionID: sessionID,
		starting:  true,
	}
	p.bastion.termMgr.lives[sessionID] = live
	p.mu.Unlock()

	p.startBastionLiveTerminalAsync(live, svc)
}

func (p *Page) bastionReconnectTerminal(sessionID string, svc ui.Services) {
	if p == nil || p.client == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if !p.bastionIsAppReady() {
		p.refreshBastionTail(sessionID, svc)
		return
	}

	p.mu.RLock()
	needProbe := !p.bastion.termMgr.libChecked || !p.bastion.termMgr.libAvailable
	p.mu.RUnlock()
	var probedAvail bool
	if needProbe {
		_, probedAvail = hasLocalBastionGhosttyLib()
	}

	p.mu.Lock()
	if p.bastion.termMgr.lives == nil {
		p.bastion.termMgr.lives = make(map[string]*bastionLiveTerminal)
	}
	if needProbe {
		p.bastion.termMgr.libChecked = true
		p.bastion.termMgr.libAvailable = probedAvail
		if !probedAvail {
			p.bastion.termMgr.libErr = "需部署 ghostty-vt.dll 以启用原生交互终端"
		} else {
			p.bastion.termMgr.libErr = ""
		}
	}
	if !p.bastion.termMgr.libAvailable {
		p.mu.Unlock()
		p.refreshBastionTail(sessionID, svc)
		return
	}
	old := p.bastion.termMgr.lives[sessionID]
	live := &bastionLiveTerminal{
		sessionID: sessionID,
		starting:  true,
	}
	p.bastion.termMgr.lives[sessionID] = live
	p.mu.Unlock()

	closeBastionLiveHandle(old)
	invalidateSafe(svc)
	p.startBastionLiveTerminalAsync(live, svc)
}

func (p *Page) startBastionLiveTerminalAsync(live *bastionLiveTerminal, svc ui.Services) {
	sessionID := live.sessionID
	go func() {
		defer func() {
			if r := recover(); r != nil {
				p.mu.Lock()
				if p.bastion.termMgr.lives[sessionID] == live {
					live.starting = false
					live.connected = false
					live.err = fmt.Sprintf("终端初始化异常已安全拦截: %v", r)
				}
				p.mu.Unlock()
				invalidateSafe(svc)
			}
		}()

		wsConn := newBastionWSConn(p.client, sessionID, bastionWSOptions{
			OnStatus: func(connected bool, err error) {
				p.mu.Lock()
				if p.bastion.termMgr.lives[sessionID] == live {
					live.connected = connected
					if err != nil && !connected {
						live.err = err.Error()
					} else if connected {
						live.err = ""
						live.exited = false
					}
				}
				p.mu.Unlock()
				invalidateSafe(svc)
			},
			OnOutput: func(_ []byte) {
				invalidateSafe(svc)
			},
		})

		term, err := terminal.New(terminal.Options{
			Conn:      wsConn,
			Font:      terminal.Font{Size: 13},
			Padding:   terminal.Padding{X: 8, Y: 6},
			Theme:     bastionTerminalTheme(false),
			DarkTheme: bastionTerminalTheme(true),
			OnTitle: func(title string) {
				p.mu.Lock()
				if p.bastion.termMgr.lives[sessionID] == live {
					live.title = strings.TrimSpace(title)
				}
				p.mu.Unlock()
				invalidateSafe(svc)
			},
			OnExit: func(_ int) {
				p.mu.Lock()
				if p.bastion.termMgr.lives[sessionID] == live {
					live.connected = false
					live.exited = true
				}
				p.mu.Unlock()
				invalidateSafe(svc)
			},
		})
		if err != nil {
			_ = wsConn.Close()
			p.mu.Lock()
			if p.bastion.termMgr.lives[sessionID] == live {
				live.starting = false
				live.connected = false
				live.err = err.Error()
			}
			p.mu.Unlock()
			invalidateSafe(svc)
			return
		}

		p.mu.Lock()
		if p.bastion.termMgr.lives[sessionID] != live {
			p.mu.Unlock()
			_ = term.Close()
			return
		}
		live.conn = wsConn
		live.term = term
		live.starting = false
		live.connected = wsConn.IsConnected()
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func closeBastionLiveHandle(live *bastionLiveTerminal) {
	if live == nil {
		return
	}
	if live.term != nil {
		_ = live.term.Close()
		return
	}
	if live.conn != nil {
		_ = live.conn.Close()
	}
}

func (p *Page) bastionCloseTerminal(sessionID string) {
	if p == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	p.mu.Lock()
	live := p.bastion.termMgr.lives[sessionID]
	if live != nil {
		delete(p.bastion.termMgr.lives, sessionID)
		if p.bastion.selectedID == sessionID && live.conn != nil {
			if tail := live.conn.Tail(); tail != "" {
				p.bastion.tailOutput = tail
			}
		}
	}
	p.mu.Unlock()

	closeBastionLiveHandle(live)
}

func (p *Page) bastionCloseAllTerminals() {
	if p == nil {
		return
	}
	p.mu.Lock()
	var handles []*bastionLiveTerminal
	for id, live := range p.bastion.termMgr.lives {
		if live != nil {
			handles = append(handles, live)
		}
		delete(p.bastion.termMgr.lives, id)
	}
	p.mu.Unlock()

	for _, live := range handles {
		closeBastionLiveHandle(live)
	}
}

func (p *Page) bastionClearTerminal(sessionID string) bool {
	if p == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	p.mu.RLock()
	live := p.bastion.termMgr.lives[sessionID]
	var term *terminal.Terminal
	if live != nil {
		term = live.term
	}
	p.mu.RUnlock()
	if term == nil {
		return false
	}
	return term.ClearScreen()
}

// bastionSendInterrupt sends {"type":"interrupt"} directly over the live WS
// when connected. Returns false if no live WS is connected so the caller falls
// back to the REST interrupt endpoint.
func (p *Page) bastionSendInterrupt(sessionID string, svc ui.Services) bool {
	if p == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	p.mu.RLock()
	live := p.bastion.termMgr.lives[sessionID]
	var conn *bastionWSConn
	if live != nil && live.conn != nil && live.conn.IsConnected() {
		conn = live.conn
	}
	p.mu.RUnlock()
	if conn == nil {
		return false
	}

	go func() {
		err := conn.Interrupt()
		if err != nil && p.client != nil {
			ctx, cancel := opsCtx()
			err = p.client.InterruptBastionSession(ctx, sessionID)
			cancel()
		}
		p.mu.Lock()
		if err != nil {
			p.bastion.err = "发送 Ctrl+C 失败: " + err.Error()
		} else {
			p.bastion.statusMsg = "已向会话 " + sessionID + " 发送中断信号 (Ctrl+C)"
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
	return true
}

func (p *Page) bastionLiveStatus(sessionID string) (hasLive, hasTerm, connected, starting, exited bool, errMsg, liveTail string) {
	if p == nil || strings.TrimSpace(sessionID) == "" {
		return false, false, false, false, false, "", ""
	}
	p.mu.RLock()
	live := p.bastion.termMgr.lives[sessionID]
	if live != nil {
		hasLive = true
		hasTerm = live.term != nil
		connected = live.connected
		starting = live.starting
		exited = live.exited
		errMsg = live.err
		if live.conn != nil {
			liveTail = live.conn.Tail()
		}
	}
	p.mu.RUnlock()
	return hasLive, hasTerm, connected, starting, exited, errMsg, liveTail
}

func (p *Page) renderBastionTerminalViewport(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	selected *api.BastionSessionSummary,
	tailOutput string,
	termH float32,
	termBg, stageHeaderBg, stageBorder ui.Color,
) {
	if selected == nil {
		renderBastionFallbackViewport(
			c, pal, nil, tailOutput, termH, stageHeaderBg, stageBorder,
			"接入 SSH 桥接会话后可直接在原生终端中交互输入",
		)
		return
	}

	isOnline := selected.State == "" || strings.EqualFold(selected.State, "connected")
	p.bastionEnsureTerminal(selected.ID, isOnline, svc)

	p.mu.RLock()
	live := p.bastion.termMgr.lives[selected.ID]
	var term *terminal.Terminal
	var starting, exited bool
	var liveErr, liveTail string
	if live != nil {
		term = live.term
		starting = live.starting
		exited = live.exited
		liveErr = live.err
		if live.conn != nil {
			liveTail = live.conn.Tail()
		}
	}
	libErr := p.bastion.termMgr.libErr
	p.mu.RUnlock()

	// Active native Ghostty VT interactive terminal (1:1 BastionTerminalPanel.tsx).
	if term != nil {
		if exited || liveErr != "" {
			bannerMsg := "终端 WebSocket 连接已断开"
			if liveErr != "" {
				bannerMsg = "终端连接异常：" + liveErr
			}
			ui.Row(c).
				Key("bst-ws-status-banner-"+selected.ID).
				WidthPercent(100).
				Background(ui.RGBA(245, 158, 11, 0.14)).
				BorderWidth(0, 0, 1, 0).
				BorderColor(stageBorder).
				Padding(6, 11).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					ui.Text(c, bannerMsg).FontSize(11).TextColor(ui.Hex("#FBBF24")).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if isOnline {
						reBtn := bastionDarkBtn(c, "bst-ws-banner-reconnect-"+selected.ID, "refresh", "重连", false)
						if reBtn.Clicked() {
							p.bastionReconnectTerminal(selected.ID, svc)
						}
					}
				})
		}

		ui.Column(c).
			Key("bst-ghostty-stage-"+selected.ID).
			WidthPercent(100).
			Height(termH).
			MinHeight(240).
			Background(termBg).
			Children(func() {
				terminal.View(c.Key("bst-ghostty-"+selected.ID), term).
					Grow(1).
					FillWidth()
			})
		return
	}

	if starting {
		ui.Column(c).
			Key("bst-ghostty-loading-"+selected.ID).
			WidthPercent(100).
			Height(termH).
			MinHeight(240).
			Background(termBg).
			Center().
			Gap(8).
			Children(func() {
				theme.LiveSpinner(c, pal, 18)
				ui.Text(c, "正在建立 SSH 原生交互终端连接…").FontSize(12).TextColor(ui.Hex("#94A3B8"))
			})
		return
	}

	displayOut := liveTail
	if displayOut == "" {
		displayOut = tailOutput
	}
	if displayOut == "" && selected.TailPreview != "" {
		displayOut = selected.TailPreview
	}

	hint := "需部署 ghostty-vt.dll 以启用原生交互终端"
	if !isOnline {
		hint = "该 SSH 桥接会话已断开"
	} else if liveErr != "" {
		hint = "原生交互终端暂不可用：" + liveErr
	} else if libErr != "" {
		hint = libErr
	}

	renderBastionFallbackViewport(c, pal, selected, displayOut, termH, stageHeaderBg, stageBorder, hint)
}
