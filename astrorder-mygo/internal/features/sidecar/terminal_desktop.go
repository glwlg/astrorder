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
	starting      bool
	started       bool
	exited        bool
	exitCode      int
	title         string
	dir           string
	loadErr       string
	libChecked    bool
	libAvailable  bool
	showFallback  bool
	headlessHint  string
	appReadyFn    func() bool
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

func (p *Panel) closePlatformTerminal() {
	p.mu.Lock()
	term := p.termState.term
	p.termState.term = nil
	p.termState.starting = false
	p.termState.started = false
	p.termState.exited = false
	p.termState.title = ""
	p.mu.Unlock()

	if term != nil {
		_ = term.Close()
	}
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

func (p *Panel) startNativeTerminal(workspace string, svc ui.Services) {
	if !p.isAppReady() {
		p.mu.Lock()
		p.termState.headlessHint = "桌面运行时未就绪，已保持零进程开销；可使用下方快速命令或 Bastion SSH 执行。"
		p.mu.Unlock()
		p.appendTerminalLog("info", "当前处于无头/预览环境，原生 PTY 未启动；可使用快速命令控制台或 Bastion SSH。")
		svc.Invalidate()
		return
	}

	p.mu.Lock()
	if p.termState.starting {
		p.mu.Unlock()
		return
	}
	old := p.termState.term
	p.termState.term = nil
	p.termState.starting = true
	p.termState.exited = false
	p.termState.exitCode = 0
	p.termState.loadErr = ""
	p.termState.showFallback = false
	p.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	svc.Invalidate()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				p.mu.Lock()
				p.termState.starting = false
				p.termState.loadErr = fmt.Sprintf("终端初始化异常已安全拦截: %v", r)
				p.mu.Unlock()
				svc.Invalidate()
			}
		}()

		if _, ok := hasLocalGhosttyLib(); !ok {
			p.mu.Lock()
			p.termState.starting = false
			p.termState.libChecked = true
			p.termState.libAvailable = false
			p.termState.loadErr = fmt.Sprintf("未在本地检测到 %s，已自动降级到快速命令 / Bastion 终端", ghosttyLibFileName())
			p.mu.Unlock()
			svc.Invalidate()
			return
		}

		dir := resolveLocalWorkspaceDir(workspace)
		term, err := terminal.New(terminal.Options{
			Dir:       dir,
			Font:      terminal.Font{Size: 12.5},
			Padding:   terminal.Padding{X: 8, Y: 6},
			Theme:     braunTerminalTheme(false),
			DarkTheme: braunTerminalTheme(true),
			OnTitle: func(title string) {
				p.mu.Lock()
				p.termState.title = strings.TrimSpace(title)
				p.mu.Unlock()
				svc.Invalidate()
			},
			OnExit: func(code int) {
				p.mu.Lock()
				p.termState.exited = true
				p.termState.exitCode = code
				p.mu.Unlock()
				svc.Invalidate()
			},
		})
		if err != nil {
			p.mu.Lock()
			p.termState.starting = false
			p.termState.loadErr = err.Error()
			p.mu.Unlock()
			svc.Invalidate()
			return
		}

		p.mu.Lock()
		p.termState.term = term
		p.termState.starting = false
		p.termState.started = true
		p.termState.dir = dir
		p.termState.libChecked = true
		p.termState.libAvailable = true
		p.termState.loadErr = ""
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Panel) runLocalCommand(workspace, command string, svc ui.Services) {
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
			out, exitCode, err = execBoundedLocalShell(ctx, dir, command)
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

func execBoundedLocalShell(ctx context.Context, dir, command string) (string, int, error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", command)
	}
	if dir != "" {
		cmd.Dir = dir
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
	showFallback := p.termState.showFallback
	headlessHint := p.termState.headlessHint
	p.mu.Unlock()

	// Lazily probe & start native Ghostty PTY ONLY when live desktop app is ready
	// and user has actually opened the 终端 tab. Never spawns in headless ui.NewTester.
	if appReady && term == nil && !starting && !started && loadErr == "" && !showFallback {
		if !libChecked {
			_, libAvailable = hasLocalGhosttyLib()
			p.mu.Lock()
			p.termState.libChecked = true
			p.termState.libAvailable = libAvailable
			if !libAvailable {
				p.termState.loadErr = fmt.Sprintf("本地未检测到 %s，已自动切换至快速命令 / Bastion 控制台", ghosttyLibFileName())
			}
			p.mu.Unlock()
		}
		if libAvailable {
			p.startNativeTerminal(snap.workspace, svc)
			starting = true
		} else {
			p.mu.Lock()
			loadErr = p.termState.loadErr
			p.mu.Unlock()
		}
	}

	// Active native Ghostty PTY terminal view.
	if term != nil && !showFallback {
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

	// Graceful Braun ET66 fallback card + Quick Command / Bastion runner.
	p.renderDesktopTerminalFallback(c, pal, snap, svc, appReady, loadErr, headlessHint, term != nil)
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
	headerTitle := title
	if headerTitle == "" {
		if snap.workspace != "" {
			headerTitle = snap.workspace
		} else {
			headerTitle = "本地工作区终端"
		}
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
					ui.Text(c, headerTitle).
						Font("monospace").
						FontSize(11.5).
						FontWeight(600).
						TextColor(pal.Ink).
						SingleLine().
						TruncateMiddle().
						Grow(1)

					clearBtn := compactKeycap(c, pal, "trash", "清屏", "清空终端屏幕", false)
					if clearBtn.Clicked() {
						term.ClearScreen()
					}

					bastionBtn := compactKeycap(c, pal, "wifi", "远程命令", "切换到快速命令 / Bastion SSH 视图", false)
					if bastionBtn.Clicked() {
						p.mu.Lock()
						p.termState.showFallback = true
						p.mu.Unlock()
					}

					restartBtn := compactKeycap(c, pal, "refresh", "重启", "重新启动工作区 Shell", false)
					if restartBtn.Clicked() {
						p.startNativeTerminal(snap.workspace, svc)
					}

					stopBtn := compactKeycap(c, pal, "x", "关闭终端", "终止并释放本地 PTY 进程", false)
					if stopBtn.Clicked() {
						p.closePlatformTerminal()
						p.mu.Lock()
						p.termState.showFallback = true
						p.mu.Unlock()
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
						relaunch := compactKeycap(c, pal, "refresh", "重新启动", "重新拉起 Shell", true)
						if relaunch.Clicked() {
							p.startNativeTerminal(snap.workspace, svc)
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
	hasLiveTerm bool,
) {
	statusLabel := "按需就绪"
	statusBg := pal.OrangeSoft
	statusInk := pal.Orange
	desc := "工作区原生终端（libghostty-vt）按需启动，避免空闲进程开销。"
	if !appReady {
		if headlessHint != "" {
			statusLabel = "离线回退"
			statusBg = pal.WellBg
			statusInk = pal.Muted
			desc = headlessHint
		} else {
			desc = "原生 GPU 终端仅在桌面运行时按需启动；当前可使用下方快速命令或 Bastion SSH 执行。"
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
			// Status & launch card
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
							wsLabel := snap.workspace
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
						launchLabel := "打开终端"
						if hasLiveTerm {
							launchLabel = "返回原生终端"
						}
						openBtn := compactKeycap(c, pal, "terminal", launchLabel, "启动或返回原生工作区 PTY 终端", true)
						if openBtn.Clicked() {
							if hasLiveTerm {
								p.mu.Lock()
								p.termState.showFallback = false
								p.mu.Unlock()
							} else {
								p.startNativeTerminal(snap.workspace, svc)
							}
						}

						bastionJump := compactKeycap(c, pal, "external-link", "前往 Bastion SSH", "打开运维 · Bastion SSH 远程终端", false)
						if bastionJump.Clicked() {
							p.jumpToBastionOps()
						}

						if snap.workspace != "" {
							copyCd := compactKeycap(c, pal, "copy", "复制 cd", "复制工作区切换命令到剪贴板", false)
							if copyCd.Clicked() {
								svc.WriteClipboard("cd " + snap.workspace)
								p.store.PushToast("已复制 cd 命令", state.ToastSuccess, 2*time.Second)
							}
						}
					})
				})

			// Built-in quick Bastion / local shell command runner.
			p.renderBastionQuickRunner(c, pal, snap, svc, true, p.runLocalCommand)
		})
}
