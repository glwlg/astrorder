//go:build windows

package updater

import (
	"context"
	"debug/pe"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"astrorder.dev/app-server/internal/lifecycle"
)

// ApplyPackage verifies the downloaded NSIS installer and runs it silently in
// an independent process. NSIS gracefully closes Astrorder.exe, stops
// astrorder-app.exe via astrorderctl, keeps astrorder-sessiond.exe running and
// stages astrorder-sessiond.exe.new, then relaunches Astrorder.exe when /LAUNCH
// is supplied.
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
			return result, fmt.Errorf("hash installer package: %w", err)
		}
		if !strings.EqualFold(actual, opts.ExpectedSHA256) {
			return result, fmt.Errorf("installer SHA-256 mismatch: expected %s, got %s", opts.ExpectedSHA256, actual)
		}
	}
	if err := validateWindowsInstallerPE(opts.PackagePath); err != nil {
		return result, err
	}

	installDir := strings.TrimSpace(opts.InstallDir)
	if installDir == "" && opts.RootDir != "" {
		installDir = ResolveInstallDir(opts.RootDir, "windows")
	}
	result.InstalledPath = installDir

	cmdParts := []string{syscall.EscapeArg(opts.PackagePath), "/S"}
	if opts.Relaunch {
		cmdParts = append(cmdParts, "/LAUNCH")
	}
	// NSIS requires /D=<dir> to be the final argument without surrounding quotes,
	// even when the target path contains spaces; use SysProcAttr.CmdLine so Go
	// does not wrap /D=... in quotes.
	if installDir != "" {
		cmdParts = append(cmdParts, "/D="+filepath.Clean(installDir))
	}

	cmd := exec.CommandContext(ctx, opts.PackagePath)
	if err := lifecycle.ConfigureIndependentProcess(cmd); err != nil {
		return result, err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = strings.Join(cmdParts, " ")
	if err := cmd.Start(); err != nil {
		return result, fmt.Errorf("launch NSIS silent upgrade: %w", err)
	}
	if err := cmd.Wait(); err != nil {
		return result, fmt.Errorf("NSIS silent upgrade failed: %w", err)
	}

	if opts.RootDir != "" {
		daemonExe := filepath.Join(opts.RootDir, "bin", lifecycle.DaemonBinaryName())
		if check, err := lifecycle.CheckDaemonUpdate(daemonExe); err == nil && check.UpdateAvailable {
			result.DaemonUpdateStaged = true
		}
	}
	result.OK = true
	result.Relaunched = opts.Relaunch
	result.Message = "已完成 Windows 客户端在线更新"
	if result.DaemonUpdateStaged {
		result.Message += "；小内核已暂存为待激活版本，可在托盘或设置中手动更新"
	}
	_ = os.Remove(filepath.Join(opts.StateDir, "updates", "staged.json"))
	return result, nil
}

func validateWindowsInstallerPE(path string) error {
	bin, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("invalid Windows installer executable: %w", err)
	}
	defer bin.Close()
	if bin.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || bin.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return errors.New("downloaded installer is not a valid Windows executable")
	}
	return nil
}
