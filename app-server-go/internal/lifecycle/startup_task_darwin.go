//go:build darwin

package lifecycle

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const darwinDaemonLaunchAgentLabel = "com.astrorder.daemon"

func darwinDaemonPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, "Library", "LaunchAgents", darwinDaemonLaunchAgentLabel+".plist"), nil
}

// QueryStartupTask checks whether the macOS LaunchAgent plist is installed.
func QueryStartupTask() string {
	path, err := darwinDaemonPlistPath()
	if err != nil {
		return "not_installed"
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return "installed"
	}
	return "not_installed"
}

// InstallStartupTask installs a per-user macOS LaunchAgent that starts the Session Daemon on login.
func InstallStartupTask(ctlExecutable, stateDir, rootDir string) error {
	plistPath, err := darwinDaemonPlistPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return fmt.Errorf("create LaunchAgents directory: %w", err)
	}
	logsDir := filepath.Join(filepath.Clean(stateDir), "logs")
	_ = os.MkdirAll(logsDir, 0o700)

	args := []string{
		filepath.Clean(ctlExecutable),
		"daemon",
		"start",
		"--root", filepath.Clean(rootDir),
		"--state-dir", filepath.Clean(stateDir),
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n<dict>\n")
	b.WriteString("\t<key>Label</key>\n\t<string>" + xmlEscape(darwinDaemonLaunchAgentLabel) + "</string>\n")
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, arg := range args {
		b.WriteString("\t\t<string>" + xmlEscape(arg) + "</string>\n")
	}
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>StandardOutPath</key>\n\t<string>" + xmlEscape(filepath.Join(logsDir, "launchagent-daemon.log")) + "</string>\n")
	b.WriteString("\t<key>StandardErrorPath</key>\n\t<string>" + xmlEscape(filepath.Join(logsDir, "launchagent-daemon.log")) + "</string>\n")
	b.WriteString("</dict>\n</plist>\n")

	if err := atomicWrite(plistPath, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write LaunchAgent plist: %w", err)
	}

	domain := "gui/" + strconv.Itoa(os.Getuid())
	_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+darwinDaemonLaunchAgentLabel).Run()
	_ = exec.Command("/bin/launchctl", "bootstrap", domain, plistPath).Run()
	return nil
}

// UninstallStartupTask removes the per-user macOS LaunchAgent plist.
func UninstallStartupTask() error {
	plistPath, err := darwinDaemonPlistPath()
	if err != nil {
		return err
	}
	domain := "gui/" + strconv.Itoa(os.Getuid())
	_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+darwinDaemonLaunchAgentLabel).Run()
	if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
