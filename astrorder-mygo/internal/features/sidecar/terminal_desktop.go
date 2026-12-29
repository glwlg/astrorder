//go:build !js

package sidecar

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type platformTerminalState struct {
	term          *terminal.Terminal
	startSeq      uint64
	starting      bool
	started       bool
	exited        bool
	exitCode      int
	title         string
	workspace     string
	connectionID  string
	dir           string
	loadErr       string
	libChecked    bool
	libAvailable  bool
	headlessHint  string
	appReadyFn    func() bool
	hasGhosttyFn  func() (string, bool)
	newTerminalFn func(opts terminal.Options) (*terminal.Terminal, error)
	runLocalCmdFn func(ctx context.Context, dir, command string) (string, int, error)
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

func (p *Panel) closePlatformTerminal() {
	p.mu.Lock()
	p.termState.startSeq++
	term := p.termState.term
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

	if term != nil {
		_ = term.Close()
	}
}

func (p *Panel) refreshPlatformTerminal(snap panelSnapshot, svc ui.Services) {
	p.mu.Lock()
	p.termState.libChecked = false
	p.termState.loadErr = ""
	p.termState.headlessHint = ""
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
			p.startNativeTerminal(snap.workspace, snap.connectionID, svc)
			return
		}
	}
	svc.Invalidate()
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
	cp.CursorText = ui.Hex("#FFFFFF")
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
	p = strings.TrimSpace(p)
	if len(p) >= 2 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' {
		return true
	}
	return strings.HasPrefix(p, `\\`)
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
//
// On Windows:
//   - WSL Linux paths (starting with "/") launch an interactive WSL PTY via
//     `wsl.exe --cd <workspace>` (adding `-d <distro>` when connectionID is `wsl:<distro>`).
//   - Native Windows paths (`C:\...`, `P:\...`, UNC) launch the default shell with Dir set.
//
// On macOS/Linux:
//   - Launches the default login shell with Dir set to resolveLocalWorkspaceDir(workspace).
func buildWorkspaceTerminalOptions(workspace, connectionID string) terminal.Options {
	return buildWorkspaceTerminalOptionsForOS(runtime.GOOS, workspace, connectionID, resolveLocalWorkspaceDir)
}

func buildWorkspaceTerminalOptionsForOS(
	goos, workspace, connectionID string,
	resolveDir func(string) string,
) terminal.Options {
	ws := strings.TrimSpace(workspace)
	distro := parseWSLDistro(connectionID)

	opts := terminal.Options{
		Font:      terminal.Font{Size: 12.5},
		Padding:   terminal.Padding{X: 8, Y: 6},
		Theme:     braunTerminalTheme(false),
		DarkTheme: braunTerminalTheme(true),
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

func (p *Panel) startNativeTerminal(workspace, connectionID string, svc ui.Services) {
	if !p.isAppReady() {
		p.mu.Lock()
		p.termState.headlessHint = "桌面运行时未就绪，原生 PTY 未启动；可使用下方本地工作区快速命令。"
		p.mu.Unlock()
		p.appendTerminalLog("info", "当前处于无头/预览环境，原生 PTY 未启动；可使用本地工作区快速命令控制台。")
		svc.Invalidate()
		return
	}

	p.mu.Lock()
	if p.termState.starting {
		p.mu.Unlock()
		return
	}
	p.termState.startSeq++
	seq := p.termState.startSeq
	old := p.termState.term
	newFn := p.termState.newTerminalFn
	p.termState.term = nil
	p.termState.starting = true
	p.termState.exited = false
	p.termState.exitCode = 0
	p.termState.title = ""
	p.termState.loadErr = ""
	p.termState.headlessHint = ""
	p.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	svc.Invalidate()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				p.mu.Lock()
				if p.termState.startSeq == seq {
					p.termState.starting = false
					p.termState.loadErr = fmt.Sprintf("终端初始化异常已安全拦截: %v", r)
				}
				p.mu.Unlock()
				svc.Invalidate()
			}
		}()

		if _, ok := p.probeGhosttyLib(); !ok {
			p.mu.Lock()
			if p.termState.startSeq == seq {
				p.termState.starting = false
				p.termState.libChecked = true
				p.termState.libAvailable = false
				p.termState.loadErr = fmt.Sprintf("未在本地检测到 %s，已自动切换至本地工作区快速命令模式", ghosttyLibFileName())
			}
			p.mu.Unlock()
			svc.Invalidate()
			return
		}

		opts := buildWorkspaceTerminalOptions(workspace, connectionID)
		if opts.Dir != "" && len(opts.Command) == 0 && resolveLocalWorkspaceDir(opts.Dir) == "" {
			opts.Dir = ""
		}
		opts.OnTitle = func(title string) {
			p.mu.Lock()
			if p.termState.startSeq == seq {
				p.termState.title = strings.TrimSpace(title)
			}
			p.mu.Unlock()
			svc.Invalidate()
		}
		opts.OnExit = func(code int) {
			p.mu.Lock()
			if p.termState.startSeq == seq {
				p.termState.exited = true
				p.termState.exitCode = code
			}
			p.mu.Unlock()
			svc.Invalidate()
		}

		var term *terminal.Terminal
		var err error
		if newFn != nil {
			term, err = newFn(opts)
		} else {
			term, err = terminal.New(opts)
		}
		if err != nil {
			p.mu.Lock()
			if p.termState.startSeq == seq {
				p.termState.starting = false
				p.termState.loadErr = err.Error()
			}
			p.mu.Unlock()
			svc.Invalidate()
			return
		}

		p.mu.Lock()
		if p.termState.startSeq != seq {
			p.mu.Unlock()
			if term != nil {
				_ = term.Close()
			}
			return
		}
		p.termState.term = term
		p.termState.starting = false
		p.termState.started = true
		p.termState.workspace = workspace
		p.termState.connectionID = connectionID
		p.termState.dir = opts.Dir
		p.termState.libChecked = true
		p.termState.libAvailable = true
		p.termState.loadErr = ""
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Panel) runLocalCommand(workspace, connectionID, command string, svc ui.Services) {
	command = strings.TrimSpace(command)
	if command == "" {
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
	svc.Invalidate()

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
		svc.Invalidate()
	}()
}

func execBoundedLocalShell(ctx context.Context, workspace, connectionID, command string) (string, int, error) {
	ws := strings.TrimSpace(workspace)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		distro := parseWSLDistro(connectionID)
		if strings.HasPrefix(ws, "/") {
			args := []string{"--cd", ws, "--", "sh", "-lc", command}
			if distro != "" {
				args = append([]string{"-d", distro}, args...)
			}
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

func (p *Panel) renderTerminalTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	appReady := p.isAppReady()

	p.mu.Lock()
	term := p.termState.term
	starting := p.termState.starting
	started := p.termState.started
	exited := p.termState.exited
	exitCode := p.termState.exitCode
	title := p.termState.title
	loadErr := p.termState.loadErr
	libChecked := p.termState.libChecked
	libAvailable := p.termState.libAvailable
	headlessHint := p.termState.headlessHint
	p.mu.Unlock()

	// Auto-start native Ghostty PTY automatically when desktop app is ready and
	// user opens the Sidecar 终端 tab. Never spawns in headless ui.NewTester.
	if appReady && term == nil && !starting && !started && loadErr == "" {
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
			p.startNativeTerminal(snap.workspace, snap.connectionID, svc)
			starting = true
		} else {
			p.mu.Lock()
			loadErr = p.termState.loadErr
			p.mu.Unlock()
		}
	}

	// Active native Ghostty PTY terminal view (full-bleed, zero redundant input bar).
	if term != nil {
		p.renderLiveNativeTerminal(c, pal, snap, svc, term, title, exited, exitCode)
		return
	}

	// Loading state while spawning PTY.
	if starting {
		ui.Column(c).
			Key("sidecar-terminal-loading").
			Grow(1).
			FillWidth().
			Center().
			Gap(8).
			Children(func() {
				theme.LiveSpinner(c, pal, 20)
				ui.Text(c, "正在启动工作区终端...").FontSize(12.5).TextColor(pal.Muted)
			})
		return
	}

	// Graceful local-workspace-only fallback when libghostty-vt is unavailable or headless.
	p.renderDesktopTerminalFallback(c, pal, snap, svc, appReady, loadErr, headlessHint)
}

func (p *Panel) renderLiveNativeTerminal(
	c *ui.Context,
	pal theme.Palette,
	snap panelSnapshot,
	svc ui.Services,
	term *terminal.Terminal,
	title string,
	exited bool,
	exitCode int,
) {
	wsLabel := strings.TrimSpace(snap.workspace)
	if wsLabel == "" {
		wsLabel = strings.TrimSpace(title)
	}
	if wsLabel == "" {
		wsLabel = "本地工作区终端"
	}

	ui.Column(c).
		Key("sidecar-terminal-live").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Children(func() {
			ui.Row(c).
				Height(34).
				FillWidth().
				Padding(0, 10).
				Gap(6).
				AlignItems(ui.Center).
				Background(pal.SidebarBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					dotCol := pal.Emerald
					if exited {
						dotCol = pal.Amber
					}
					theme.StatusDot(c, dotCol, 7)

					pathText := ui.Text(c, wsLabel).
						Font("monospace").
						FontSize(11.5).
						FontWeight(600).
						TextColor(pal.Ink).
						SingleLine().
						TruncateMiddle().
						Grow(1)
					if title != "" && title != wsLabel {
						pathText.Tooltip(title)
					}

					clearBtn := compactKeycap(c, pal, "trash", "清屏", "清空终端屏幕", false)
					if clearBtn.Clicked() {
						term.ClearScreen()
					}

					restartBtn := compactKeycap(c, pal, "refresh", "重启终端", "重新启动当前工作区终端", false)
					if restartBtn.Clicked() {
						p.startNativeTerminal(snap.workspace, snap.connectionID, svc)
					}

					if strings.TrimSpace(snap.workspace) != "" {
						copyCd := compactKeycap(c, pal, "copy", "复制 cd", "复制工作区切换命令到剪贴板", false)
						if copyCd.Clicked() {
							svc.WriteClipboard(shellCdCommand(snap.workspace))
							p.store.PushToast("已复制 cd 命令", state.ToastSuccess, 2*time.Second)
						}
					}
				})

			if exited {
				ui.Row(c).
					FillWidth().
					Padding(5, 10).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.AmberSoft).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						ui.Text(c, fmt.Sprintf("终端进程已退出 (code %d)", exitCode)).
							FontSize(11.5).
							TextColor(pal.Amber).
							Grow(1)
						relaunch := compactKeycap(c, pal, "refresh", "重新启动", "重新拉起工作区 Shell", true)
						if relaunch.Clicked() {
							p.startNativeTerminal(snap.workspace, snap.connectionID, svc)
						}
					})
			}

			terminal.View(c, term).Grow(1).FillWidth()
		})
}

func (p *Panel) renderDesktopTerminalFallback(
	c *ui.Context,
	pal theme.Palette,
	snap panelSnapshot,
	svc ui.Services,
	appReady bool,
	loadErr string,
	headlessHint string,
) {
	statusLabel := "按需就绪"
	statusBg := pal.OrangeSoft
	statusInk := pal.Orange
	desc := "原生工作区终端（libghostty-vt）将在桌面运行时自动启动。"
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

	ui.Column(c).
		Key("sidecar-terminal-fallback").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Padding(12, 12).
		Gap(10).
		Children(func() {
			// Local workspace status & launch card.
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
							wsLabel := strings.TrimSpace(snap.workspace)
							if wsLabel == "" {
								wsLabel = "默认用户目录"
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
							Background(statusBg).
							Shrink(0).
							Children(func() {
								ui.Text(c, statusLabel).
									FontSize(10.5).
									FontWeight(650).
									TextColor(statusInk).
									NoWrap()
							})
					})

					ui.Text(c, desc).
						FontSize(11.5).
						LineHeight(1.45).
						TextColor(pal.Muted)

					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						openBtn := compactKeycap(c, pal, "terminal", "打开终端", "启动原生工作区 PTY 终端", true)
						if openBtn.Clicked() {
							p.startNativeTerminal(snap.workspace, snap.connectionID, svc)
						}

						if strings.TrimSpace(snap.workspace) != "" {
							copyCd := compactKeycap(c, pal, "copy", "复制 cd", "复制工作区切换命令到剪贴板", false)
							if copyCd.Clicked() {
								svc.WriteClipboard(shellCdCommand(snap.workspace))
								p.store.PushToast("已复制 cd 命令", state.ToastSuccess, 2*time.Second)
							}
						}
					})
				})

			// Minimal local-workspace-only quick command runner fallback.
			p.renderLocalWorkspaceQuickRunner(c, pal, snap, svc, p.runLocalCommand)
		})
}
