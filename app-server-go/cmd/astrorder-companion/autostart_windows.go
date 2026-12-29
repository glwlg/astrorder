//go:build windows

package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	companionRunRegistryKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	companionRunRegistryName = "AstrorderCompanion"
)

var (
	modShell32Open    = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = modShell32Open.NewProc("ShellExecuteW")
)

func getAutostartStatus() (available bool, enabled bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, companionRunRegistryKey, registry.QUERY_VALUE)
	if err != nil {
		return true, false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(companionRunRegistryName)
	if err != nil {
		return true, false
	}
	return true, strings.TrimSpace(val) != ""
}

func setAutostartEnabled(enabled bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, companionRunRegistryKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开开机自启注册表失败: %w", err)
	}
	defer k.Close()
	if enabled {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("读取程序路径失败: %w", err)
		}
		cmdVal := fmt.Sprintf("\"%s\"", exe)
		return k.SetStringValue(companionRunRegistryName, cmdVal)
	}
	_ = k.DeleteValue(companionRunRegistryName)
	return nil
}

func openBrowserURL(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(target)
	r, _, err := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0,
		0,
		1, // SW_SHOWNORMAL
	)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW failed (%d): %v", r, err)
	}
	return nil
}
