//go:build js

package ops

import (
	"strings"
	"syscall/js"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

type bastionTerminalManager struct{}

func bastionWSDialOptions(_, _ string) *websocket.DialOptions {
	// Browser WebSocket API does not allow custom headers; auth uses ticket/token query params or cookies.
	return nil
}

func bastionWSOriginFallback() string {
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return ""
	}
	return strings.TrimRight(loc.Get("origin").String(), "/")
}

func (p *Page) bastionIsAppReady() bool                                 { return false }
func (p *Page) bastionEnsureTerminal(string, bool, ui.Services)         {}
func (p *Page) bastionReconnectTerminal(sessionID string, svc ui.Services) {
	p.refreshBastionTail(sessionID, svc)
}
func (p *Page) bastionCloseTerminal(string)                 {}
func (p *Page) bastionCloseAllTerminals()                   {}
func (p *Page) bastionClearTerminal(string) bool            { return false }
func (p *Page) bastionSendInterrupt(string, ui.Services) bool { return false }

func (p *Page) bastionLiveStatus(string) (hasLive, hasTerm, connected, starting, exited bool, errMsg, liveTail string) {
	return false, false, false, false, false, "", ""
}

func (p *Page) renderBastionTerminalViewport(
	c *ui.Context,
	pal theme.Palette,
	_ ui.Services,
	selected *api.BastionSessionSummary,
	tailOutput string,
	termH float32,
	_, stageHeaderBg, stageBorder ui.Color,
) {
	displayOut := tailOutput
	if displayOut == "" && selected != nil && selected.TailPreview != "" {
		displayOut = selected.TailPreview
	}
	hint := "需部署 ghostty-vt.dll 以启用原生交互终端"
	if selected == nil {
		hint = "接入 SSH 桥接会话后可查看终端实时输出"
	} else if selected.State != "" && !strings.EqualFold(selected.State, "connected") {
		hint = "该 SSH 桥接会话已断开"
	}
	renderBastionFallbackViewport(c, pal, selected, displayOut, termH, stageHeaderBg, stageBorder, hint)
}
