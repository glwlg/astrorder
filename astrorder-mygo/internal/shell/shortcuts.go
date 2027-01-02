package shell

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
)

// DefaultWorkbenchShortcuts returns the canonical default accelerator strings for all
// customizable Workbench and OS global actions.
func DefaultWorkbenchShortcuts() map[string]string {
	return map[string]string{
		"quickHud":              "Alt+Space",
		"startMeetingRecording": "Ctrl+Alt+R",
		"search":                "Ctrl+K",
		"newSession":            "Ctrl+N",
		"refresh":               "Ctrl+R",
		"settings":              "Ctrl+,",
		"sidebar":               "Ctrl+B",
		"sidecar":               `Ctrl+\`,
		"toggleTheme":           "Ctrl+Shift+D",
		"togglePerfHud":         "F12",
		"chat":                  "Ctrl+Alt+1",
		"monitor":               "Ctrl+Alt+2",
		"fileTree":              "Ctrl+Shift+E",
		"terminal":              "Ctrl+`",
		"blackboard":            "Ctrl+Alt+B",
	}
}

// ParseShortcutAccelerator converts a human-readable shortcut string (such as "Ctrl+K",
// "CmdOrCtrl+Shift+D", "Alt+Space", "Ctrl+Alt+R", "Ctrl+,", `Ctrl+\`, "F12") into a
// MyGo 1.0 (ui.Modifiers, ui.Key) binding.
//
// Standard "Ctrl+<key>" (without Alt/Super) binds to ui.Cmd so Cmd+Key on macOS and
// Ctrl+Key on Windows/Linux match seamlessly. Explicit "Ctrl+Alt+<key>" keeps ui.Ctrl|ui.Alt.
func ParseShortcutAccelerator(raw string) (ui.Modifiers, ui.Key, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, 0, false
	}

	// Normalize common punctuation symbols before splitting on '+'.
	// Handle trailing literal '+' (e.g. "Ctrl++") gracefully.
	var parts []string
	if strings.HasSuffix(trimmed, "++") {
		head := strings.TrimSuffix(trimmed, "++")
		if head != "" {
			parts = strings.Split(head, "+")
		}
		parts = append(parts, "Equal")
	} else {
		parts = strings.Split(trimmed, "+")
	}

	var (
		hasCtrl  bool
		hasCmd   bool
		hasAlt   bool
		hasShift bool
		hasSuper bool
		keyTok   string
	)
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "ctrl", "control":
			hasCtrl = true
		case "cmdorctrl", "commandorcontrol", "mod":
			hasCmd = true
		case "cmd", "command", "meta", "super", "win":
			hasSuper = true
		case "alt", "option", "opt":
			hasAlt = true
		case "shift":
			hasShift = true
		default:
			keyTok = tok
		}
	}
	if keyTok == "" {
		return 0, 0, false
	}

	normKey := normalizeShortcutKeyToken(keyTok)
	var mods ui.Modifiers
	switch {
	case hasCmd:
		mods |= ui.Cmd
	case hasCtrl && !hasAlt && !hasSuper:
		mods |= ui.Cmd
	default:
		if hasCtrl {
			mods |= ui.Ctrl
		}
		if hasSuper {
			mods |= ui.Super
		}
	}
	if hasAlt {
		mods |= ui.Alt
	}
	if hasShift {
		mods |= ui.Shift
	}

	// Direct match for punctuation & special keys that ui.ParseKeyShortcut expects as literal glyphs.
	if directKey, ok := parseDirectUIKey(keyTok); ok {
		return mods, directKey, true
	}

	// Canonical path using MyGo's built-in accelerator parser.
	var canonParts []string
	switch {
	case hasCmd:
		canonParts = append(canonParts, "CmdOrCtrl")
	case hasCtrl && !hasAlt && !hasSuper:
		canonParts = append(canonParts, "CmdOrCtrl")
	default:
		if hasCtrl {
			canonParts = append(canonParts, "Ctrl")
		}
		if hasSuper {
			canonParts = append(canonParts, "Super")
		}
	}
	if hasAlt {
		canonParts = append(canonParts, "Alt")
	}
	if hasShift {
		canonParts = append(canonParts, "Shift")
	}
	canonParts = append(canonParts, normKey)

	ks, err := ui.ParseKeyShortcut(strings.Join(canonParts, "+"))
	if err == nil && !ks.IsZero() {
		outMods := ks.Mods
		if hasCmd || (hasCtrl && !hasAlt && !hasSuper) {
			outMods = (outMods &^ (ui.Ctrl | ui.Super)) | ui.Cmd
		}
		return outMods, ks.Key, true
	}
	return 0, 0, false
}

func parseDirectUIKey(tok string) (ui.Key, bool) {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case ",", "comma":
		return ui.KeyComma, true
	case ".", "period":
		return ui.KeyPeriod, true
	case "/", "slash":
		return ui.KeySlash, true
	case `\`, "backslash":
		return ui.KeyBackslash, true
	case "`", "~", "backquote", "grave":
		return ui.KeyBackquote, true
	case "-", "minus":
		return ui.KeyMinus, true
	case "=", "equal", "plus":
		return ui.KeyEqual, true
	case "[", "bracketleft":
		return ui.KeyBracketLeft, true
	case "]", "bracketright":
		return ui.KeyBracketRight, true
	case ";", "semicolon":
		return ui.KeySemicolon, true
	case "'", "quote":
		return ui.KeyQuote, true
	default:
		return 0, false
	}
}

func normalizeShortcutKeyToken(tok string) string {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case ",", "comma":
		return ","
	case ".", "period":
		return "."
	case "/", "slash":
		return "/"
	case `\`, "backslash":
		return `\`
	case "`", "~", "backquote", "grave":
		return "`"
	case "-", "minus":
		return "-"
	case "=", "equal", "plus":
		return "="
	case "[", "bracketleft":
		return "["
	case "]", "bracketright":
		return "]"
	case ";", "semicolon":
		return ";"
	case "'", "quote":
		return "'"
	case "esc":
		return "Escape"
	case "return":
		return "Enter"
	case "del":
		return "Delete"
	case "bs":
		return "Backspace"
	case "arrowup":
		return "Up"
	case "arrowdown":
		return "Down"
	case "arrowleft":
		return "Left"
	case "arrowright":
		return "Right"
	default:
		if len(tok) == 1 {
			return strings.ToUpper(tok)
		}
		return tok
	}
}

// NormalizeGlobalHotkeyAccelerator converts a saved binding into a canonical
// mygo.GlobalShortcut accelerator string (e.g. "Ctrl+Alt+R", "Alt+Space").
func NormalizeGlobalHotkeyAccelerator(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "ctrl", "control":
			out = append(out, "Ctrl")
		case "cmdorctrl", "commandorcontrol":
			out = append(out, "CmdOrCtrl")
		case "cmd", "command", "super", "meta", "win":
			out = append(out, "Super")
		case "alt", "option", "opt":
			out = append(out, "Alt")
		case "shift":
			out = append(out, "Shift")
		default:
			out = append(out, normalizeShortcutKeyToken(tok))
		}
	}
	return strings.Join(out, "+")
}

// ShortcutBinding returns the effective accelerator string for actionID (empty if explicitly unbound).
func (w *Workbench) ShortcutBinding(actionID string) string {
	if w == nil {
		return ""
	}
	defaults := DefaultWorkbenchShortcuts()
	w.mu.Lock()
	val, exists := w.shortcutBindings[actionID]
	w.mu.Unlock()
	if exists {
		return strings.TrimSpace(val)
	}
	return defaults[actionID]
}

// ApplyShortcutBindings updates Workbench's live shortcut map, hot-reloads OS global
// hotkeys on desktop, notifies conflict toasts when requested, persists local ShellPrefs,
// and bumps shortcutRev so declarative ui.Shortcut bindings immediately rebind.
func (w *Workbench) ApplyShortcutBindings(bindings map[string]string, notifyConflicts bool) {
	if w == nil {
		return
	}
	defaults := DefaultWorkbenchShortcuts()
	merged := make(map[string]string, len(defaults)+len(bindings))
	for k, v := range defaults {
		merged[k] = v
	}
	for k, v := range bindings {
		key := strings.TrimSpace(k)
		if key != "" {
			merged[key] = strings.TrimSpace(v)
		}
	}

	w.mu.Lock()
	w.shortcutBindings = merged
	w.mu.Unlock()

	if w.tray != nil {
		errs := w.tray.ReloadHotkeys(
			NormalizeGlobalHotkeyAccelerator(merged["quickHud"]),
			NormalizeGlobalHotkeyAccelerator(merged["startMeetingRecording"]),
		)
		if notifyConflicts && len(errs) > 0 && w.store != nil {
			var parts []string
			for acc, err := range errs {
				parts = append(parts, fmt.Sprintf("%s（%v）", acc, err))
			}
			w.store.PushToast("部分全局热键注册冲突，可在快捷键设置中更换："+strings.Join(parts, "；"), state.ToastWarning, 5*time.Second)
		}
	}

	w.shortcutLocalRev().Notify()
	if w.hud != nil {
		w.hud.notify()
	}
	_ = w.SaveShellPrefs()
}

func (w *Workbench) shortcutLocalRev() *state.LocalRev {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	if w.shortcutRev == nil {
		w.shortcutRev = state.NewLocalRev()
	}
	r := w.shortcutRev
	w.mu.Unlock()
	return r
}
