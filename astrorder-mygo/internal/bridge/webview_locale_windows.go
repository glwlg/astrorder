//go:build windows

package bridge

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	winMUILanguageName     = 0x8 // MUI_LANGUAGE_NAME
	winLocaleNameMaxLength = 85  // LOCALE_NAME_MAX_LENGTH
)

var (
	kernel32LocaleDLL               = syscall.NewLazyDLL("kernel32.dll")
	procGetUserPreferredUILanguages = kernel32LocaleDLL.NewProc("GetUserPreferredUILanguages")
	procGetUserDefaultLocaleName    = kernel32LocaleDLL.NewProc("GetUserDefaultLocaleName")
	procGetSystemDefaultLocaleName  = kernel32LocaleDLL.NewProc("GetSystemDefaultLocaleName")
)

// detectOSLanguages queries Windows' user display languages directly via
// kernel32.dll (zero subprocesses): GetUserPreferredUILanguages first, falling
// back to GetUserDefaultLocaleName, GetSystemDefaultLocaleName, and env vars.
func detectOSLanguages() []string {
	if langs := windowsPreferredUILanguages(); len(langs) > 0 {
		return langs
	}
	if tag := windowsLocaleName(procGetUserDefaultLocaleName); tag != "" {
		return []string{tag}
	}
	if tag := windowsLocaleName(procGetSystemDefaultLocaleName); tag != "" {
		return []string{tag}
	}
	return parseEnvLocaleList(os.Getenv)
}

func windowsPreferredUILanguages() []string {
	if procGetUserPreferredUILanguages.Find() != nil {
		return nil
	}
	var count, size uint32
	ok, _, _ := procGetUserPreferredUILanguages.Call(
		winMUILanguageName,
		uintptr(unsafe.Pointer(&count)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 || size == 0 {
		return nil
	}
	buf := make([]uint16, size)
	ok, _, _ = procGetUserPreferredUILanguages.Call(
		winMUILanguageName,
		uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 {
		return nil
	}
	var out []string
	start := 0
	for i, ch := range buf {
		if ch == 0 {
			if i > start {
				out = append(out, syscall.UTF16ToString(buf[start:i]))
			}
			start = i + 1
		}
	}
	return out
}

func windowsLocaleName(proc *syscall.LazyProc) string {
	if proc == nil || proc.Find() != nil {
		return ""
	}
	buf := make([]uint16, winLocaleNameMaxLength)
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}
