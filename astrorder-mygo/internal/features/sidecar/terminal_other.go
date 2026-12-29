//go:build js

package sidecar

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type platformTerminalState struct{}

func (p *Panel) closePlatformTerminal() {}

func (p *Panel) refreshPlatformTerminal(_ panelSnapshot, svc ui.Services) {
	svc.Invalidate()
}

func (p *Panel) renderTerminalTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	ws := strings.TrimSpace(snap.workspace)

	ui.Column(c).
		Key("sidecar-terminal-wasm").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Padding(12, 12).
		Gap(10).
		Children(func() {
			ui.Column(c).
				FillWidth().
				Padding(12, 12).
				Gap(8).
				Radius(10).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Shrink(0).
				Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Box(c).
							Size(28, 28).
							Radius(7).
							Background(pal.OrangeSoft).
							Center().
							Shrink(0).
							Children(func() {
								if svg := theme.Icon("terminal"); svg != nil {
									ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange)
								}
							})

						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, "工作区终端").
								FontSize(13).
								FontWeight(650).
								TextColor(pal.Ink).
								SingleLine()
							wsLabel := ws
							if wsLabel == "" {
								wsLabel = "浏览器 WASM 运行模式"
							}
							ui.Text(c, wsLabel).
								Font("monospace").
								FontSize(11).
								TextColor(pal.Muted).
								SingleLine().
								TruncateMiddle()
						})

						ui.Box(c).
							Padding(2, 7).
							Radius(99).
							Background(pal.BlueSoft).
							Shrink(0).
							Children(func() {
								ui.Text(c, "浏览器模式").
									FontSize(10.5).
									FontWeight(650).
									TextColor(pal.Blue).
									NoWrap()
							})
					})

					ui.Text(c, "浏览器 WASM 环境不直接访问本机 PTY。请在桌面端打开原生工作区终端，或复制下方 cd 命令在系统终端中进入工作区。").
						FontSize(11.5).
						LineHeight(1.45).
						TextColor(pal.Muted)

					if ws != "" {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
							copyCd := compactKeycap(c, pal, "copy", "复制 cd", "复制工作区切换命令到剪贴板", true)
							if copyCd.Clicked() {
								svc.WriteClipboard(shellCdCommand(ws))
								p.store.PushToast("已复制 cd 命令", state.ToastSuccess, 2*time.Second)
							}
						})
					}
				})

			// Compact read-only Braun LCD command preview for local workspace path.
			ui.Column(c).
				Key("sidecar-terminal-wasm-lcd").
				Grow(1).
				FillWidth().
				MinHeight(100).
				Padding(12, 12).
				Gap(6).
				Radius(9).
				Background(pal.LCDBg).
				Border(1, pal.BorderStrong).
				Children(func() {
					if ws != "" {
						ui.Text(c, "$ "+shellCdCommand(ws)).
							Font("monospace").
							FontSize(12).
							TextColor(pal.Orange)
						ui.Text(c, "复制上述命令并在本地系统终端运行，即可快速进入当前工作区。").
							Font("monospace").
							FontSize(11).
							LineHeight(1.45).
							TextColor(pal.LCDMuted)
					} else {
						ui.Text(c, "当前会话未绑定本地工作区路径。").
							Font("monospace").
							FontSize(11.5).
							TextColor(pal.LCDMuted)
					}
				})
		})
}
