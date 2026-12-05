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
	"time"
	"unsafe"

	"astrorder.dev/app-server/internal/lifecycle"
	"golang.org/x/sys/windows"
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
	if strings.EqualFold(filepath.Ext(opts.PackagePath), ".json") {
		return applyWindowsDeltaPlan(ctx, opts)
	}
	if err := validateWindowsInstallerPE(opts.PackagePath); err != nil {
		return result, err
	}

	installDir := strings.TrimSpace(opts.InstallDir)
	if installDir == "" && opts.RootDir != "" {
		installDir = ResolveInstallDir(opts.RootDir, "windows")
	}
	result.InstalledPath = installDir

	// Close any running 64-bit Astrorder.exe in installDir BEFORE launching the
	// 32-bit NSIS installer (32-bit PowerShell under WOW64 cannot read 64-bit
	// Get-Process.Path). Never touch or stop astrorder-sessiond.exe.
	if installDir != "" {
		closeInstalledDesktopProcesses(installDir, opts.DesktopPID, 10*time.Second)
	}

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

	cmdLine := strings.Join(cmdParts, " ")
	cmd, err := startIndependentProcess(func() *exec.Cmd {
		c := exec.CommandContext(ctx, opts.PackagePath)
		c.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdLine}
		return c
	})
	if err != nil {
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

func closeInstalledDesktopProcesses(installDir string, desktopPID int, wait time.Duration) {
	targetExe := strings.ToLower(filepath.Clean(filepath.Join(installDir, "Astrorder.exe")))
	pids := findProcessPIDsByExecutable(targetExe)
	if desktopPID > 0 && desktopPID != os.Getpid() {
		if id, err := lifecycle.InspectProcess(desktopPID); err == nil {
			if strings.EqualFold(filepath.Clean(id.ExecutablePath), targetExe) {
				found := false
				for _, existing := range pids {
					if existing == desktopPID {
						found = true
						break
					}
				}
				if !found {
					pids = append(pids, desktopPID)
				}
			}
		}
	}
	if len(pids) == 0 {
		return
	}
	for _, pid := range pids {
		if pid <= 0 || pid == os.Getpid() {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			continue
		}
		_ = windows.TerminateProcess(h, 0)
		_, _ = windows.WaitForSingleObject(h, uint32(wait/time.Millisecond))
		_ = windows.CloseHandle(h)
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		remaining := findProcessPIDsByExecutable(targetExe)
		if len(remaining) == 0 {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func findProcessPIDsByExecutable(targetExeLower string) []int {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil
	}
	var matches []int
	for {
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		if name == "astrorder.exe" {
			pid := int(entry.ProcessID)
			if pid > 0 && pid != os.Getpid() {
				if id, err := lifecycle.InspectProcess(pid); err == nil {
					if strings.ToLower(filepath.Clean(id.ExecutablePath)) == targetExeLower {
						matches = append(matches, pid)
					}
				}
			}
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return matches
}
