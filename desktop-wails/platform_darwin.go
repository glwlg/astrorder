//go:build darwin

package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const macDesktopLaunchAgentLabel = "com.astrorder.desktop"

func macDesktopLaunchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, "Library", "LaunchAgents", macDesktopLaunchAgentLabel+".plist"), nil
}

func getStartupSettings(isPackaged bool) (StartupSettings, error) {
	if !isPackaged {
		return StartupSettings{Available: false, Enabled: false}, nil
	}
	plistPath, err := macDesktopLaunchAgentPath()
	if err != nil {
		return StartupSettings{Available: false, Enabled: false}, nil
	}
	if info, statErr := os.Stat(plistPath); statErr == nil && !info.IsDir() {
		return StartupSettings{Available: true, Enabled: true}, nil
	}
	return StartupSettings{Available: true, Enabled: false}, nil
}

func setStartupEnabled(isPackaged bool, enabled bool) (StartupSettings, error) {
	if !isPackaged {
		return StartupSettings{Available: false, Enabled: false}, fmt.Errorf("startup settings only supported in packaged installations")
	}
	plistPath, err := macDesktopLaunchAgentPath()
	if err != nil {
		return StartupSettings{Available: false, Enabled: false}, err
	}
	domain := "gui/" + strconv.Itoa(os.Getuid())
	if !enabled {
		_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+macDesktopLaunchAgentLabel).Run()
		if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
			return StartupSettings{Available: true, Enabled: true}, err
		}
		return StartupSettings{Available: true, Enabled: false}, nil
	}

	exe, err := os.Executable()
	if err != nil {
		return StartupSettings{Available: true, Enabled: false}, fmt.Errorf("get executable path: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil && resolved != "" {
		exe = resolved
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return StartupSettings{Available: true, Enabled: false}, fmt.Errorf("create LaunchAgents directory: %w", err)
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n<dict>\n")
	b.WriteString("\t<key>Label</key>\n\t<string>" + xmlEscapeText(macDesktopLaunchAgentLabel) + "</string>\n")
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	b.WriteString("\t\t<string>" + xmlEscapeText(exe) + "</string>\n")
	b.WriteString("\t\t<string>--packaged</string>\n")
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("</dict>\n</plist>\n")

	if err := os.WriteFile(plistPath, []byte(b.String()), 0o644); err != nil {
		return StartupSettings{Available: true, Enabled: false}, fmt.Errorf("write LaunchAgent plist: %w", err)
	}
	_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+macDesktopLaunchAgentLabel).Run()
	_ = exec.Command("/bin/launchctl", "bootstrap", domain, plistPath).Run()
	return StartupSettings{Available: true, Enabled: true}, nil
}

func xmlEscapeText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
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
		cleaned := filepath.Clean(trimmed)
		if _, err := os.Stat(cleaned); err != nil {
			return false, err
		}
		valid = append(valid, cleaned)
	}
	if len(valid) == 0 {
		return false, nil
	}

	const jxaScript = `ObjC.import('AppKit');
ObjC.import('Foundation');
function run(argv) {
  const pb = $.NSPasteboard.generalPasteboard;
  pb.clearContents;
  const urls = $.NSMutableArray.array;
  for (let i = 0; i < argv.length; i++) {
    urls.addObject($.NSURL.fileURLWithPath($(argv[i])));
  }
  if (!pb.writeObjects(urls)) {
    throw new Error('NSPasteboard writeObjects failed');
  }
  return 'OK';
}`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := append([]string{"-l", "JavaScript", "-e", jxaScript, "--"}, valid...)
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", args...).CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("写入 macOS 剪贴板失败: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.Contains(string(out), "OK"), nil
}

// notifyPlatform sends a native macOS notification via osascript argv passing
// (user/agent strings are never interpolated into script source).
func (s *ShellService) notifyPlatform(title, body string, _ ...string) (bool, error) {
	const script = `on run argv
	set notifTitle to item 1 of argv
	set notifBody to item 2 of argv
	display notification notifBody with title notifTitle
end run`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, title, body)
	if out, err := cmd.CombinedOutput(); err != nil {
		return false, fmt.Errorf("macOS 通知发送失败，请检查系统通知设置: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
