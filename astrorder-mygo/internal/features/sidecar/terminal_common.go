package sidecar

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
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
	p.localRev().Notify()
}

func (p *Panel) clearTerminalLogs() {
	p.mu.Lock()
	p.termLogs = nil
	p.mu.Unlock()
	p.localRev().Notify()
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

func (p *Panel) refreshTerminalTab(snap panelSnapshot) {
	p.refreshPlatformTerminal(snap)
}

func isWindowsDriveOrUNCPath(p string) bool {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' {
		return true
	}
	return strings.HasPrefix(p, `\\`)
}

func shellCdCommand(workspace string) string {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return "cd"
	}
	if isWindowsDriveOrUNCPath(ws) {
		winPath := strings.ReplaceAll(ws, "/", `\`)
		// Strip embedded double quotes rather than POSIX \" escaping, which cmd.exe does not honor.
		clean := strings.ReplaceAll(winPath, `"`, "")
		if strings.IndexFunc(clean, unicode.IsSpace) >= 0 {
			return `cd /d "` + clean + `"`
		}
		return "cd /d " + clean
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
	onRunLocal func(workspace, connectionID, command string),
) {
	submitCommand := func() {
		running, _ := p.snapshotTerminalLogs()
		cmd := strings.TrimSpace(p.termCmdInputSig().Peek())
		if cmd == "" || running {
			return
		}
		p.termCmdInputSig().Set("")
		if onRunLocal != nil {
			snap := p.snapshot()
			onRunLocal(snap.workspace, snap.connectionID, cmd)
			return
		}
		p.appendTerminalLog("info", "当前运行环境不支持本地命令执行。")
	}

	lcdBgFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).LCDBg }
	borderStrongFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).BorderStrong }
	cardBgFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).CardBg }
	borderFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Border }
	orangeFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Orange }
	inkFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Ink }
	subtleFn := func() s.Color { return theme.For(p.store.DarkSig().Get()).Subtle }

	ui.Column().
		Key("sidecar-terminal-runner").
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(180), s.Gap(8)).
		Children(func() {
			// Braun ET66 dark LCD monospace output console (reactive to logs & dark mode).
			ui.Column().
				Key("sidecar-terminal-lcd").
				Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(100), s.Radius(9), s.Background(lcdBgFn), s.BorderWidth(1), s.BorderColor(borderStrongFn), s.Overflow(s.Clip)).
				Children(func() {
					ui.ScrollView().Key("sidecar-terminal-log-scroll").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
						ui.Dynamic(func() {
							pal := theme.For(p.store.DarkSig().Get())
							p.localRev().Track()
							_, logs := p.snapshotTerminalLogs()

							ui.Column().Style(s.Width(s.Fill), s.Padding(10, 10), s.Gap(4)).Children(func() {
								if len(logs) == 0 {
									ui.Text("本地工作区快速命令就绪 — 输入命令后按回车或点击「执行」。").
										Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.LCDMuted))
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
									ui.Text(entry.Text).
										Key(fmt.Sprintf("tlog-%d", i)).
										Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.42), s.TextColor(col))
								}
							})
						})
					})
				})

			// Persistent command input row (keeps TextInputBase focused while typing).
			ui.Row().
				Key("sidecar-terminal-input-row").
				Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.NoShrink(true)).
				Children(func() {
					ui.Row().
						Style(s.Grow(1), s.MinWidth(0), s.Height(30), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.Radius(8), s.Background(cardBgFn), s.BorderWidth(1), s.BorderColor(borderFn)).
						Children(func() {
							ui.Text("$").Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(700), s.TextColor(orangeFn), s.NoWrap(true))
							ui.TextInputBase(p.termCmdInputSig()).
								Placeholder("输入工作区命令 (如 git status)...").
								OnSubmit(func() {
									submitCommand()
								}).
								Style(s.Grow(1), s.Font("monospace"), s.FontSize(12), s.TextColor(inkFn), s.PlaceholderColor(subtleFn)).
								Label("输入工作区终端命令")
						})

					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						cmdText := p.termCmdInputSig().Get()
						p.localRev().Track()
						running, _ := p.snapshotTerminalLogs()

						runLabel := "执行"
						if running {
							runLabel = "执行中…"
						}
						runBtn := compactKeycap(pal, "send", runLabel, "在当前工作区执行命令", !running && strings.TrimSpace(cmdText) != "")
						runBtn.OnClick(func() {
							submitCommand()
						})

						clearBtn := compactKeycap(pal, "trash", "清空", "清空控制台输出", false)
						clearBtn.OnClick(func() {
							p.clearTerminalLogs()
						})
					})
				})
		})
}
