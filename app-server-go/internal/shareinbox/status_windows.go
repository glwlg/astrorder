//go:build windows

package shareinbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func (s *Service) Status(ctx context.Context) ShareTargetStatus {
	status := ShareTargetStatus{
		Platform:     "windows",
		Supported:    true,
		EndpointFile: s.EndpointFile(),
	}
	installDir := strings.TrimSpace(s.installDir)
	if installDir != "" {
		exe := filepath.Join(installDir, "share-target", "AstrorderShareTarget.exe")
		manifest := filepath.Join(installDir, "share-target", "AppxManifest.xml")
		if _, err := os.Stat(exe); err == nil {
			status.ExecutablePath = exe
		}
		if _, err := os.Stat(manifest); err == nil {
			status.ManifestPath = manifest
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		probeCtx,
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-Command",
		`(Get-AppxPackage -Name 'Astrorder.ShareTarget' -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty PackageFullName)`,
	)
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err == nil {
		pkg := strings.TrimSpace(string(out))
		if pkg != "" {
			status.Registered = true
			status.PackageFullName = pkg
			status.Message = "已注册为 Windows 系统共享目标（微信「转发 → 其他应用 → 星序」可用）"
			return status
		}
	}
	status.Message = "尚未注册 Windows 系统共享目标"
	return status
}
