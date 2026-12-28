//go:build js

package sidecar

import (
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type platformTerminalState struct{}

func (p *Panel) closePlatformTerminal() {}

func (p *Panel) renderTerminalTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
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
							ui.Text(c, "远程与外部终端").
								FontSize(13).
								FontWeight(650).
								TextColor(pal.Ink).
								SingleLine()
							wsLabel := snap.workspace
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

					ui.Text(c, "浏览器 WASM 环境不直接访问本机 PTY。可通过 Bastion SSH 远程终端执行命令，或复制工作区路径在系统外部终端打开。").
						FontSize(11.5).
						LineHeight(1.45).
						TextColor(pal.Muted)

					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						bastionJump := compactKeycap(c, pal, "external-link", "前往 Bastion SSH", "打开运维 · Bastion SSH 远程终端控制台", true)
						if bastionJump.Clicked() {
							p.jumpToBastionOps()
						}

						if snap.workspace != "" {
							copyCd := compactKeycap(c, pal, "copy", "复制外部终端命令", "复制工作区 cd 命令到剪贴板", false)
							if copyCd.Clicked() {
								svc.WriteClipboard("cd " + snap.workspace)
								p.store.PushToast("已复制外部终端 cd 命令", state.ToastSuccess, 2*time.Second)
							}
						}
					})
				})

			// Bastion SSH remote command runner works seamlessly over HTTP from WASM.
			p.renderBastionQuickRunner(c, pal, snap, svc, false, nil)
		})
}
