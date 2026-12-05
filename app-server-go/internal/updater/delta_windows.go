//go:build windows

package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/lifecycle"
)

func applyWindowsDeltaPlan(ctx context.Context, opts ApplyOptions) (ApplyResult, error) {
	result := ApplyResult{
		Version:  opts.Version,
		Platform: runtime.GOOS,
		Arch:     runtime.GOARCH,
	}
	raw, err := os.ReadFile(opts.PackagePath)
	if err != nil {
		return result, fmt.Errorf("read delta plan: %w", err)
	}
	var plan DeltaPlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return result, fmt.Errorf("decode delta plan: %w", err)
	}
	if len(plan.Steps) == 0 {
		return result, errors.New("delta update plan contains no steps")
	}

	installDir := strings.TrimSpace(opts.InstallDir)
	if installDir == "" && opts.RootDir != "" {
		installDir = ResolveInstallDir(opts.RootDir, "windows")
	}
	if installDir == "" {
		return result, errors.New("unable to determine Windows install directory for delta update")
	}
	installDir = filepath.Clean(installDir)
	result.InstalledPath = installDir

	// 1. Gracefully close installed desktop shell (never touches astrorder-sessiond.exe).
	closeInstalledDesktopProcesses(installDir, opts.DesktopPID, 10*time.Second)

	// 2. Stop big kernel (astrorder-app.exe) via installed astrorderctl.exe ONLY.
	rootDir := strings.TrimSpace(opts.RootDir)
	if rootDir == "" {
		rootDir = filepath.Join(installDir, "server")
	}
	if opts.StateDir != "" {
		ctlExe := filepath.Join(rootDir, "bin", "astrorderctl.exe")
		if _, statErr := os.Stat(ctlExe); statErr == nil {
			stopCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			stopCmd := exec.CommandContext(stopCtx, ctlExe, "service", "app", "stop", "--root", rootDir, "--state-dir", opts.StateDir)
			_ = stopCmd.Run()
			cancel()
		}
	}

	// 3. Apply only the changed component steps atomically.
	daemonStaged, err := applyDeltaStepsToInstallDir(installDir, plan)
	if err != nil {
		return result, err
	}

	// 4. Keep Windows Add/Remove Programs DisplayVersion in sync (best-effort).
	if ver := strings.TrimSpace(plan.Version); ver != "" {
		_ = exec.Command("reg.exe", "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Astrorder`, "/v", "DisplayVersion", "/t", "REG_SZ", "/d", ver, "/f").Run()
	}

	if !daemonStaged && rootDir != "" {
		daemonExe := filepath.Join(rootDir, "bin", lifecycle.DaemonBinaryName())
		if check, cErr := lifecycle.CheckDaemonUpdate(daemonExe); cErr == nil && check.UpdateAvailable {
			daemonStaged = true
		}
	}
	result.DaemonUpdateStaged = daemonStaged

	// 5. Relaunch Astrorder.exe --packaged (which starts updated astrorder-app.exe).
	if opts.Relaunch {
		desktopExe := filepath.Join(installDir, "Astrorder.exe")
		if _, statErr := os.Stat(desktopExe); statErr == nil {
			cmd, launchErr := startIndependentProcess(func() *exec.Cmd {
				c := exec.Command(desktopExe, "--packaged")
				c.Dir = installDir
				return c
			})
			if launchErr == nil {
				_ = cmd.Process.Release()
				result.Relaunched = true
			}
		}
	}

	result.OK = true
	result.Message = fmt.Sprintf("已完成 Windows 增量在线更新（仅更新 %d 个变更组件）", len(plan.Steps))
	if result.DaemonUpdateStaged {
		result.Message += "；小内核已暂存为待激活版本，可在托盘或设置中手动更新"
	}
	if opts.StateDir != "" {
		_ = os.Remove(filepath.Join(opts.StateDir, "updates", "staged.json"))
	}
	return result, nil
}
