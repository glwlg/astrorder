// Package lifecycle implements pure, platform-agnostic exit and shared-kernel
// lifecycle decisions for the classic Wails desktop edition.
package lifecycle

import "strings"

const (
	// DefaultTrayExitLabel is shown when Wails runs standalone as the primary desktop binary.
	DefaultTrayExitLabel = "退出桌面窗口（后台任务继续运行）"
	// ClassicSecondaryTrayExitLabel is shown when running as classic secondary binary
	// (Astrorder-Wails.exe / Astrorder-Legacy.exe) alongside the primary native MyGo client.
	ClassicSecondaryTrayExitLabel = "退出经典版窗口（不影响主服务与原生版）"
)

// ExitDecision describes whether exiting the Wails desktop client should stop
// the shared big kernel (astrorder-app) or leave it running for the native client.
type ExitDecision struct {
	StopAppKernel bool
	Reason        string
}

// baseFileName extracts the final path segment across both Windows (\) and POSIX (/)
// separators so decision logic behaves identically in cross-platform unit tests.
func baseFileName(p string) string {
	trimmed := strings.TrimSpace(p)
	trimmed = strings.TrimRight(trimmed, `/\`)
	if trimmed == "" {
		return ""
	}
	if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 {
		return trimmed[idx+1:]
	}
	return trimmed
}

// IsClassicSecondaryBinary reports whether exePath refers to the preserved classic
// Wails WebView secondary executable (Astrorder-Wails.exe / Astrorder-Legacy.exe).
func IsClassicSecondaryBinary(exePath string) bool {
	switch strings.ToLower(baseFileName(exePath)) {
	case "astrorder-wails.exe", "astrorder-wails", "astrorder-legacy.exe", "astrorder-legacy":
		return true
	default:
		return false
	}
}

// DecideExitAction determines whether exiting Wails may stop the shared big kernel
// (astrorder-app). It NEVER stops the big kernel when:
//   - the running binary is the classic secondary binary (Astrorder-Wails.exe / Astrorder-Legacy.exe), OR
//   - a peer native MyGo Astrorder.exe process is currently alive.
//
// Small kernel (astrorder-sessiond) is NEVER stopped on client exit in any mode.
func DecideExitAction(exePath string, nativePeerRunning func() bool) ExitDecision {
	if IsClassicSecondaryBinary(exePath) {
		return ExitDecision{
			StopAppKernel: false,
			Reason:        "classic_secondary_binary",
		}
	}
	if nativePeerRunning != nil && nativePeerRunning() {
		return ExitDecision{
			StopAppKernel: false,
			Reason:        "native_peer_running",
		}
	}
	return ExitDecision{
		StopAppKernel: true,
		Reason:        "standalone_primary",
	}
}

// TrayExitMenuLabel returns an unmistakable tray exit menu label matching the
// active runtime role of the Wails process.
func TrayExitMenuLabel(exePath string) string {
	if IsClassicSecondaryBinary(exePath) {
		return ClassicSecondaryTrayExitLabel
	}
	return DefaultTrayExitLabel
}

// ShouldManageAppVersionOnStartup reports whether Wails may restart a running
// big kernel on version mismatch during packaged startup. Secondary classic Wails
// instances or instances coexisting with native MyGo must never disrupt the shared
// big kernel.
func ShouldManageAppVersionOnStartup(exePath string, nativePeerRunning func() bool) bool {
	return DecideExitAction(exePath, nativePeerRunning).StopAppKernel
}
