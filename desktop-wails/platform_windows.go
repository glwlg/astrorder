//go:build windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

const runRegistryKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const appRegistryName = "Astrorder"

func getStartupSettings(isPackaged bool) (StartupSettings, error) {
	if !isPackaged {
		return StartupSettings{Available: false, Enabled: false}, nil
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, runRegistryKey, registry.QUERY_VALUE)
	if err != nil {
		return StartupSettings{Available: true, Enabled: false}, nil
	}
	defer k.Close()

	val, _, err := k.GetStringValue(appRegistryName)
	if err != nil {
		return StartupSettings{Available: true, Enabled: false}, nil
	}

	return StartupSettings{Available: true, Enabled: strings.TrimSpace(val) != ""}, nil
}

func setStartupEnabled(isPackaged bool, enabled bool) (StartupSettings, error) {
	if !isPackaged {
		return StartupSettings{Available: false, Enabled: false}, fmt.Errorf("startup settings only supported in packaged installations")
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, runRegistryKey, registry.SET_VALUE)
	if err != nil {
		return StartupSettings{Available: true, Enabled: false}, fmt.Errorf("open registry key: %w", err)
	}
	defer k.Close()

	if enabled {
		exe, err := os.Executable()
		if err != nil {
			return StartupSettings{Available: true, Enabled: false}, fmt.Errorf("get executable path: %w", err)
		}
		cmdVal := fmt.Sprintf("\"%s\" --packaged", exe)
		if err := k.SetStringValue(appRegistryName, cmdVal); err != nil {
			return StartupSettings{Available: true, Enabled: false}, fmt.Errorf("set registry value: %w", err)
		}
		return StartupSettings{Available: true, Enabled: true}, nil
	}

	_ = k.DeleteValue(appRegistryName)
	return StartupSettings{Available: true, Enabled: false}, nil
}

func setClipboardFilesPlatform(paths []string) (bool, error) {
	var valid []string
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if strings.ContainsAny(trimmed, "\r\n\x00") || !filepath.IsAbs(trimmed) {
			return false, fmt.Errorf("invalid clipboard file path")
		}
		trimmed = filepath.Clean(trimmed)
		if _, err := os.Stat(trimmed); err != nil {
			return false, err
		}
		valid = append(valid, trimmed)
	}
	if len(valid) == 0 {
		return false, nil
	}

	// Newline-separated: Windows paths may contain ';' but never a newline.
	psScript := `
$ErrorActionPreference = 'Stop'
$paths = $env:ASTRORDER_CLIP_FILES -split "` + "`" + `n" | Where-Object { $_.Trim() -ne "" }
Add-Type -AssemblyName System.Windows.Forms
$strCol = New-Object System.Collections.Specialized.StringCollection
foreach ($p in $paths) { $strCol.Add($p.Trim()) }
if ($strCol.Count -gt 0) {
    $data = New-Object System.Windows.Forms.DataObject
    $data.SetFileDropList($strCol)
    [System.Windows.Forms.Clipboard]::SetDataObject($data, $true)
    Write-Output "OK"
}
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-STA", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Env = append(os.Environ(), "ASTRORDER_CLIP_FILES="+strings.Join(valid, "\n"))

	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	if err := cmd.Run(); err != nil {
		return false, err
	}
	return strings.Contains(stdout.String(), "OK"), nil
}

func (s *ShellService) notifyPlatform(title, body string, paths ...string) (bool, error) {
	// Agent-controlled text reaches PowerShell only through environment
	// variables; it is never interpolated into the script source.
	launch := ""
	if len(paths) > 0 && paths[0] != "" {
		var err error
		launch, err = s.notificationLaunchURL(paths[0])
		if err != nil {
			return false, err
		}
	}
	const psScript = `
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
$template = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$textNodes = $template.GetElementsByTagName("text")
$textNodes.Item(0).AppendChild($template.CreateTextNode($env:ASTRORDER_TOAST_TITLE)) > $null
$textNodes.Item(1).AppendChild($template.CreateTextNode($env:ASTRORDER_TOAST_BODY)) > $null
if ($env:ASTRORDER_TOAST_URL) {
  $template.DocumentElement.SetAttribute("activationType", "protocol")
  $template.DocumentElement.SetAttribute("launch", $env:ASTRORDER_TOAST_URL)
}
$toast = [Windows.UI.Notifications.ToastNotification]::new($template)
$notifier = [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier("com.astrorder.desktop")
if ($notifier.Setting -ne [Windows.UI.Notifications.NotificationSetting]::Enabled) { throw 'Windows 通知已被禁用，请检查系统通知设置。' }
$notifier.Show($toast)
`
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-STA", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Env = append(os.Environ(), "ASTRORDER_TOAST_TITLE="+title, "ASTRORDER_TOAST_BODY="+body, "ASTRORDER_TOAST_URL="+launch)
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("Windows 通知发送失败，请检查系统通知设置: %w", err)
	}
	return true, nil
}
