//go:build darwin

package updater

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"astrorder.dev/app-server/internal/lifecycle"
)

// ApplyPackage verifies and extracts a downloaded Astrorder-<ver>-darwin-<arch>.zip,
// gracefully closes the desktop shell and big kernel (leaving the running small
// kernel untouched), atomically swaps Astrorder.app, stages astrorder-sessiond.new
// into <StateDir>/runtime/bin/, and relaunches the updated app bundle.
func ApplyPackage(ctx context.Context, opts ApplyOptions) (ApplyResult, error) {
	result := ApplyResult{
		Version:  opts.Version,
		Platform: runtime.GOOS,
		Arch:     runtime.GOARCH,
	}
	if !filepath.IsAbs(opts.PackagePath) {
		return result, errors.New("update package path must be absolute")
	}
	if opts.ExpectedSHA256 != "" {
		actual, err := ComputeFileSHA256(opts.PackagePath)
		if err != nil {
			return result, fmt.Errorf("hash macOS update archive: %w", err)
		}
		if !strings.EqualFold(actual, opts.ExpectedSHA256) {
			return result, fmt.Errorf("update archive SHA-256 mismatch: expected %s, got %s", opts.ExpectedSHA256, actual)
		}
	}

	targetApp := strings.TrimSpace(opts.InstallDir)
	if targetApp == "" && opts.RootDir != "" {
		targetApp = ResolveInstallDir(opts.RootDir, "darwin")
	}
	if targetApp == "" || !strings.HasSuffix(strings.ToLower(targetApp), ".app") {
		return result, fmt.Errorf("unable to determine target Astrorder.app bundle path from %q", opts.RootDir)
	}
	targetApp = filepath.Clean(targetApp)
	result.InstalledPath = targetApp

	parentDir := filepath.Dir(targetApp)
	if err := ensureDirWritable(parentDir); err != nil {
		return result, fmt.Errorf("当前用户对 %s 无写入权限，请手动下载 DMG 拖拽覆盖安装: %w", parentDir, err)
	}

	extractDir, err := os.MkdirTemp(filepath.Join(opts.StateDir, "updates"), "extract-*")
	if err != nil {
		return result, fmt.Errorf("create update extract directory: %w", err)
	}
	defer os.RemoveAll(extractDir)

	dittoCmd := exec.CommandContext(ctx, "/usr/bin/ditto", "-xk", opts.PackagePath, extractDir)
	if out, err := dittoCmd.CombinedOutput(); err != nil {
		return result, fmt.Errorf("extract macOS update zip via ditto: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	stagedApp, err := findAppBundle(extractDir)
	if err != nil {
		return result, err
	}
	if err := validateStagedMacApp(stagedApp); err != nil {
		return result, err
	}

	// Best-effort clear quarantine flag so LaunchServices allows seamless relaunch.
	_ = exec.Command("/usr/bin/xattr", "-dr", "com.apple.quarantine", stagedApp).Run()

	// 1. Gracefully exit existing desktop GUI process so it does not restart the big kernel.
	if opts.DesktopPID > 0 && opts.DesktopPID != os.Getpid() {
		gracefulTerminatePID(opts.DesktopPID, 10*time.Second)
	}

	// 2. Gracefully stop big kernel (astrorder-app) ONLY. Never stop astrorder-sessiond!
	if opts.StateDir != "" && opts.RootDir != "" {
		_ = stopAppGracefullyIfRunning(ctx, opts.RootDir, opts.StateDir)
	}

	// 3. Atomically swap the .app bundle with rollback protection.
	backupApp := fmt.Sprintf("%s.backup-%d", targetApp, time.Now().Unix())
	hadOriginal := false
	if _, err := os.Stat(targetApp); err == nil {
		if err := os.Rename(targetApp, backupApp); err != nil {
			return result, fmt.Errorf("move current Astrorder.app aside: %w", err)
		}
		hadOriginal = true
	}

	if err := moveAppBundle(stagedApp, targetApp); err != nil {
		if hadOriginal {
			_ = os.Rename(backupApp, targetApp)
		}
		return result, fmt.Errorf("install updated Astrorder.app: %w", err)
	}

	// 4. Stage new bundled small kernel into <StateDir>/runtime/bin/astrorder-sessiond.new
	// without touching the running daemon binary.
	newBundledDaemon := filepath.Join(targetApp, "Contents", "Resources", "server", "bin", lifecycle.DaemonBinaryName())
	if opts.StateDir != "" {
		runtimeDaemon := lifecycle.RuntimeDaemonExecutablePath(opts.StateDir)
		staged, stageErr := lifecycle.StageBundledDaemon(newBundledDaemon, runtimeDaemon)
		if stageErr == nil {
			result.DaemonUpdateStaged = staged
		}
	}

	// Clean up backup bundle and staged metadata once swap succeeds.
	if hadOriginal {
		_ = os.RemoveAll(backupApp)
	}
	_ = os.Remove(filepath.Join(opts.StateDir, "updates", "staged.json"))

	// 5. Relaunch updated Astrorder.app.
	if opts.Relaunch {
		openCmd := exec.Command("/usr/bin/open", "-n", targetApp)
		if err := openCmd.Start(); err == nil {
			_ = openCmd.Process.Release()
			result.Relaunched = true
		}
	}

	result.OK = true
	result.Message = "已完成 macOS 客户端在线更新"
	if result.DaemonUpdateStaged {
		result.Message += "；小内核已暂存为待激活版本，可在菜单栏或设置中手动更新"
	}
	return result, nil
}

func ensureDirWritable(dir string) error {
	probe, err := os.CreateTemp(dir, ".astrorder-write-check-*")
	if err != nil {
		return err
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

func findAppBundle(extractDir string) (string, error) {
	direct := filepath.Join(extractDir, "Astrorder.app")
	if info, err := os.Stat(direct); err == nil && info.IsDir() {
		return direct, nil
	}
	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".app") {
			return filepath.Join(extractDir, entry.Name()), nil
		}
	}
	return "", errors.New("extracted macOS archive does not contain an Astrorder.app bundle")
}

func validateStagedMacApp(appPath string) error {
	required := []string{
		filepath.Join(appPath, "Contents", "Info.plist"),
		filepath.Join(appPath, "Contents", "MacOS", "Astrorder"),
		filepath.Join(appPath, "Contents", "Resources", "server", "bin", "astrorder-app"),
		filepath.Join(appPath, "Contents", "Resources", "server", "bin", "astrorderctl"),
		filepath.Join(appPath, "Contents", "Resources", "server", "frontend", "dist", "index.html"),
	}
	for _, p := range required {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			return fmt.Errorf("staged Astrorder.app missing required file: %s", filepath.Base(p))
		}
	}
	return nil
}

func moveAppBundle(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-filesystem move fallback (e.g. ~/Library on different volume than /Applications).
	cmd := exec.Command("/usr/bin/ditto", src, dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("copy app bundle via ditto: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func gracefulTerminatePID(pid int, wait time.Duration) {
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	time.Sleep(300 * time.Millisecond)
}

func stopAppGracefullyIfRunning(ctx context.Context, rootDir, stateDir string) error {
	values, err := lifecycle.OpenEnvironment(stateDir)
	if err != nil {
		return err
	}
	executable := values["ASTRORDER_APP_EXECUTABLE"]
	if executable == "" {
		executable = filepath.Join(rootDir, "bin", "astrorder-app")
	}
	port, err := strconv.Atoi(values["ASTRORDER_PORT"])
	if err != nil || port < 1 || port > 65535 {
		return nil
	}
	host := values["ASTRORDER_HOST"]
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	stopCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	_, err = lifecycle.StopApp(stopCtx, lifecycle.AppOptions{
		ExecutablePath: executable,
		Arguments:      []string{"--config", filepath.Join(stateDir, "production.json")},
		WorkingDir:     rootDir,
		StateDir:       stateDir,
		Address:        net.JoinHostPort(host, strconv.Itoa(port)),
		Environment:    lifecycle.ProcessEnvironment(values),
		BrowserSecret:  values["ASTRORDER_BROWSER_SECRET"],
	})
	return err
}
