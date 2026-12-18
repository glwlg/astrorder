package wechatheal

import (
	"path/filepath"
	"strings"
)

const (
	transferTargetSampleText = "hello from a win32 app using transfertarget."
	transferTargetSampleHTML = "hello <b>html</b> from win32"
)

// Result records whether a stale WeChat shareSender.exe helper process
// was terminated to recover its Cloud Files placeholder sync root.
type Result struct {
	Attempted  bool     `json:"attempted"`
	KilledPIDs []uint32 `json:"killed_pids,omitempty"`
	Detail     string   `json:"detail,omitempty"`
}

// IsTransferTargetStub detects the known WeChat Windows 4.x shareSender.exe
// fallback payload emitted when its %TEMP%\WeixinShare\Placeholders Cloud Files sync
// root becomes invalid or missing (leaving zero placeholder files and falling through
// to Microsoft's Win32 TransferTarget sample text/HTML).
func IsTransferTargetStub(title, description, text, html, url string, fileCount int) bool {
	if fileCount > 0 || strings.TrimSpace(url) != "" {
		return false
	}
	normText := strings.ToLower(strings.TrimSpace(text))
	normHTML := strings.ToLower(html)
	normTitle := strings.ToLower(strings.TrimSpace(title))
	normDesc := strings.ToLower(strings.TrimSpace(description))

	hasSampleMeta := normTitle == "win32 transfertarget sample" ||
		normTitle == "transfertarget sample" ||
		normDesc == "shared via transfertargetwatcher" ||
		strings.Contains(normHTML, transferTargetSampleHTML)

	if normText == transferTargetSampleText && hasSampleMeta {
		return true
	}
	if normText == "" && strings.Contains(normHTML, transferTargetSampleHTML) && hasSampleMeta {
		return true
	}
	return false
}

// IsShareSenderImagePath confirms a process belongs to WeChat's WinWeixinShare
// plugin helper before terminating it.
func IsShareSenderImagePath(exeName, fullPath string) bool {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(exeName), "\\", "/"))
	if !strings.EqualFold(base, "shareSender.exe") {
		return false
	}
	if strings.TrimSpace(fullPath) == "" {
		return false
	}
	lowerPath := strings.ToLower(strings.ReplaceAll(fullPath, "\\", "/"))
	return strings.Contains(lowerPath, "winweixinshare") ||
		strings.Contains(lowerPath, "weixinshare") ||
		strings.Contains(lowerPath, "xwechat")
}
