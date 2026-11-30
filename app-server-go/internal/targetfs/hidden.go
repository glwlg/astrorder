package targetfs

import (
	"io/fs"
	"path/filepath"
	"strings"
)

// alwaysHiddenSystemNames are OS-managed or virtual folders that should never
// clutter project/workspace folder pickers on either Windows or Linux (including
// Windows drives mounted under WSL /mnt/<drive>).
var alwaysHiddenSystemNames = map[string]bool{
	"system volume information": true,
	"recycler":                  true,
	"recycled":                  true,
	"config.msi":                true,
	"msocache":                  true,
	"documents and settings":    true,
	"onedrivetemp":              true,
	"windowsapps":               true,
	"lost+found":                true,
}

// driveRootSystemNames are Windows system directories that only live at a drive
// root (e.g. C:\Recovery, C:\PerfLogs) so user project subfolders with the same
// name inside a workspace remain visible.
var driveRootSystemNames = map[string]bool{
	"recovery": true,
	"perflogs": true,
	"boot":     true,
}

// IsHiddenOrSystemEntryName reports whether an entry name is a dot-hidden
// entry, a Windows $-prefixed system entry (such as $Recycle.Bin), or an
// unambiguous OS system folder.
func IsHiddenOrSystemEntryName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, ".") || strings.HasPrefix(trimmed, "$") {
		return true
	}
	lower := strings.ToLower(trimmed)
	if alwaysHiddenSystemNames[lower] {
		return true
	}
	// Windows chkdsk recovery directories: FOUND.000, FOUND.001, ...
	if strings.HasPrefix(lower, "found.") && len(lower) == 9 &&
		isASCIIDigit(lower[6]) && isASCIIDigit(lower[7]) && isASCIIDigit(lower[8]) {
		return true
	}
	return false
}

// IsHiddenOrSystemEntry reports whether an entry in parentDir should be hidden
// in folder picker mode based on both cross-platform naming rules and native
// platform file attributes (such as Windows FILE_ATTRIBUTE_HIDDEN/SYSTEM).
func IsHiddenOrSystemEntry(parentDir, name string, info fs.FileInfo) bool {
	if IsHiddenOrSystemEntryName(name) {
		return true
	}
	if isPlatformHiddenOrSystem(info) {
		return true
	}
	if isWindowsDriveRoot(parentDir) && driveRootSystemNames[strings.ToLower(strings.TrimSpace(name))] {
		return true
	}
	return false
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isWindowsDriveRoot(dir string) bool {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return false
	}
	// Native Windows drive root: C:, C:\, C:/
	if len(trimmed) >= 2 && isASCIIAlpha(trimmed[0]) && trimmed[1] == ':' {
		rest := strings.Trim(trimmed[2:], `\/`)
		return rest == ""
	}
	// WSL mounted Windows drive root: /mnt/c or /mnt/c/
	cleaned := strings.TrimRight(filepath.ToSlash(trimmed), "/")
	if len(cleaned) == 6 && strings.HasPrefix(strings.ToLower(cleaned), "/mnt/") && isASCIIAlpha(cleaned[5]) {
		return true
	}
	return false
}
