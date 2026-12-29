package sidecar

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

type terminalLogEntry struct {
	Timestamp string
	Kind      string // "cmd" | "out" | "err" | "info"
	Text      string
}

func (p *Panel) appendTerminalLog(kind, text string) {
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return
	}
	entry := terminalLogEntry{
		Timestamp: time.Now().Format("15:04:05"),
		Kind:      kind,
		Text:      text,
	}
	p.mu.Lock()
	p.termLogs = append(p.termLogs, entry)
	if len(p.termLogs) > 120 {
		p.termLogs = append([]terminalLogEntry(nil), p.termLogs[len(p.termLogs)-120:]...)
	}
	p.mu.Unlock()
}

func (p *Panel) clearTerminalLogs() {
	p.mu.Lock()
	p.termLogs = nil
	p.mu.Unlock()
}

func (p *Panel) snapshotTerminalLogs() (running bool, logs []terminalLogEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	running = p.termCmdRunning
	if len(p.termLogs) > 0 {
		logs = append([]terminalLogEntry(nil), p.termLogs...)
	}
	return
}

func (p *Panel) refreshTerminalTab(snap panelSnapshot, svc ui.Services) {
	p.refreshPlatformTerminal(snap, svc)
}

func shellCdCommand(workspace string) string {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return "cd"
	}
	if strings.IndexFunc(ws, unicode.IsSpace) >= 0 {
		escaped := strings.ReplaceAll(ws, `"`, `\"`)
		return `cd "` + escaped + `"`
	}
	return "cd " + ws
}

// renderLocalWorkspaceQuickRunner renders a minimal local-workspace-only command
// fallback when the native libghostty-vt PTY is unavailable (headless tests or
// missing native library). Strictly scoped to local workspace execution.
func (p *Panel) renderLocalWorkspaceQuickRunner(
	c *ui.Context,
	pal theme.Palette,
	snap panelSnapshot,
	svc ui.Services,
	onRunLocal func(workspace, connectionID, command string, svc ui.Services),
) {
	running, logs := p.snapshotTerminalLogs()

	submitCommand := func() {
		cmd := strings.TrimSpace(p.termCmdInput)
		if cmd == "" || running {
			return
		}
		p.termCmdInput = ""
		if onRunLocal != nil {
			onRunLocal(snap.workspace, snap.connectionID, cmd, svc)
			return
		}
		p.appendTerminalLog("info", "当前运行环境不支持本地命令执行。")
		svc.Invalidate()
	}

	ui.Column(c).
		Key("sidecar-terminal-runner").
		Grow(1).
		FillWidth().
		MinHeight(180).
		Gap(8).
		Children(func() {
			// Braun ET66 dark LCD monospace output console.
			ui.Column(c).
				Key("sidecar-terminal-lcd").
				Grow(1).
				FillWidth().
				MinHeight(100).
				Radius(9).
				Background(pal.LCDBg).
				Border(1, pal.BorderStrong).
				Clip().
				Children(func() {
					ui.Scroll(c).Key("sidecar-terminal-log-scroll").Grow(1).FillWidth().Children(func() {
						ui.Column(c).FillWidth().Padding(10, 10).Gap(4).Children(func() {
							if len(logs) == 0 {
								ui.Text(c, "本地工作区快速命令就绪 — 输入命令后按回车或点击「执行」。").
									Font("monospace").
									FontSize(11.5).
									TextColor(pal.LCDMuted)
								return
							}
							for i, entry := range logs {
								col := pal.LCDInk
								switch entry.Kind {
								case "cmd":
									col = pal.Orange
								case "err":
									col = pal.Red
								case "info":
									col = pal.LCDMuted
								}
								ui.Text(c, entry.Text).
									Key(fmt.Sprintf("tlog-%d", i)).
									Font("monospace").
									FontSize(11.5).
									LineHeight(1.42).
									TextColor(col)
							}
						})
					})
				})

			// Command input row.
			ui.Row(c).
				Key("sidecar-terminal-input-row").
				FillWidth().
				Gap(6).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					ui.Row(c).
						Grow(1).
						MinWidth(0).
						Height(30).
						Padding(0, 8).
						Gap(6).
						AlignItems(ui.Center).
						Radius(8).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Children(func() {
							ui.Text(c, "$").Font("monospace").FontSize(12).FontWeight(700).TextColor(pal.Orange).NoWrap()
							inp := ui.TextInputBase(c, &p.termCmdInput).
								Grow(1).
								Font("monospace").
								FontSize(12).
								TextColor(pal.Ink).
								Placeholder("输入工作区命令 (如 git status)...").
								PlaceholderColor(pal.Subtle).
								Label("输入工作区终端命令")
							if inp.Submitted() {
								submitCommand()
							}
						})

					runLabel := "执行"
					if running {
						runLabel = "执行中…"
					}
					runBtn := compactKeycap(c, pal, "send", runLabel, "在当前工作区执行命令", !running && strings.TrimSpace(p.termCmdInput) != "")
					if !running && runBtn.Clicked() {
						submitCommand()
					}

					clearBtn := compactKeycap(c, pal, "trash", "清空", "清空控制台输出", false)
					if clearBtn.Clicked() {
						p.clearTerminalLogs()
					}
				})
		})
}
