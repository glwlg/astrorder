package main

import (
	"strconv"
	"strings"
)

const (
	hotkeyModAlt                  uint32 = 0x0001
	hotkeyModControl              uint32 = 0x0002
	hotkeyModShift                uint32 = 0x0004
	hotkeyModNoRepeat             uint32 = 0x4000
	defaultMeetingRecordingHotkey        = "Ctrl+Alt+R"
	meetingHotkeyID               uintptr = 1
)

var hotkeyNamedKeys = map[string]uint32{
	"`":          0xC0,
	",":          0xBC,
	".":          0xBE,
	"-":          0xBD,
	"=":          0xBB,
	"/":          0xBF,
	";":          0xBA,
	"[":          0xDB,
	"]":          0xDD,
	"\\":         0xDC,
	"'":          0xDE,
	"ENTER":      0x0D,
	"SPACE":      0x20,
	"TAB":        0x09,
	"ARROWLEFT":  0x25,
	"ARROWUP":    0x26,
	"ARROWRIGHT": 0x27,
	"ARROWDOWN":  0x28,
	"HOME":       0x24,
	"END":        0x23,
	"PAGEUP":     0x21,
	"PAGEDOWN":   0x22,
}

// parseGlobalHotkey converts a frontend shortcut binding (e.g. "Ctrl+Alt+R", "F9")
// into Windows RegisterHotKey modifiers and virtual-key code.
func parseGlobalHotkey(spec string) (mods uint32, vk uint32, ok bool) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return 0, 0, false
	}
	parts := strings.Split(trimmed, "+")
	if len(parts) == 0 {
		return 0, 0, false
	}

	keyToken := strings.TrimSpace(parts[len(parts)-1])
	if keyToken == "" {
		return 0, 0, false
	}
	for _, rawMod := range parts[:len(parts)-1] {
		switch strings.ToUpper(strings.TrimSpace(rawMod)) {
		case "CTRL", "CONTROL", "CMD", "COMMAND":
			mods |= hotkeyModControl
		case "ALT", "OPTION":
			mods |= hotkeyModAlt
		case "SHIFT":
			mods |= hotkeyModShift
		default:
			return 0, 0, false
		}
	}

	upper := strings.ToUpper(keyToken)
	isFunctionKey := false
	switch {
	case len(upper) == 1 && upper[0] >= 'A' && upper[0] <= 'Z':
		vk = uint32(upper[0])
	case len(upper) == 1 && upper[0] >= '0' && upper[0] <= '9':
		vk = uint32(upper[0])
	case strings.HasPrefix(upper, "F") && len(upper) >= 2 && len(upper) <= 3:
		n, err := strconv.Atoi(upper[1:])
		if err != nil || n < 1 || n > 12 {
			return 0, 0, false
		}
		vk = uint32(0x70 + n - 1)
		isFunctionKey = true
	default:
		code, found := hotkeyNamedKeys[upper]
		if !found {
			return 0, 0, false
		}
		vk = code
	}

	if mods == 0 && !isFunctionKey {
		return 0, 0, false
	}
	return mods | hotkeyModNoRepeat, vk, true
}
