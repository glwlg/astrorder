package desktopcontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"astrorder.dev/app-server/internal/decision"
)

const (
	// BackendAuto automatically prefers cua-driver when installed and falls back to windows-mcp on Windows.
	BackendAuto = "auto"
	// BackendCuaDriver explicitly selects trycua/cua (cua-driver) cross-platform native driver.
	BackendCuaDriver = "cua-driver"
	// BackendWindowsMCP explicitly selects CursorTouch/Windows-MCP on Windows.
	BackendWindowsMCP = "windows-mcp"

	// ForegroundPolicyAutoHold keeps UIA actions in background, and calls bring_to_front ONCE
	// before foreground batches so multi-step canvas/Electron workflows stay steady with zero flicker.
	ForegroundPolicyAutoHold = "auto_hold"
	// ForegroundPolicyAlways brings the target window to front once before interactive actions.
	ForegroundPolicyAlways = "always_foreground"
	// ForegroundPolicyStrictBackground uses cua-driver's native per-action activate-and-restore.
	ForegroundPolicyStrictBackground = "strict_background"

	// ModeInteractive allows both inspection and UI input actions (click, type, shortcut, etc.).
	ModeInteractive = "interactive"
	// ModeReadOnly allows only observation actions (status, displays, windows, snapshot, screenshot, wait, clipboard get).
	ModeReadOnly = "read_only"

	DefaultCuaCommand          = "cua-driver"
	DefaultUVXCommand          = "uvx"
	DefaultPackageSpec         = "windows-mcp>=0.9.1"
	DefaultIdleTimeoutSec      = 300
	DefaultBlockedShortcuts    = "win+r,alt+f4,ctrl+alt+del,win+l"
	DefaultTakeoverCooldownSec = 15
	DefaultExcludedApps        = "1password,keepass,keepassxc,bitwarden,enpass,lastpass"
)

var (
	ErrUnsupportedPlatform  = errors.New("desktop control is not supported on this platform yet")
	ErrReadOnlyMode         = errors.New("desktop control is currently in read-only mode")
	ErrBlockedShortcut      = errors.New("shortcut is blocked by desktop control safety policy")
	ErrUserAborted          = errors.New("desktop control aborted by user (double-tap Esc)")
	ErrUserTakeover         = errors.New("desktop control paused: user took over mouse or keyboard")
	ErrConfirmationRequired = errors.New("desktop control requires explicit user confirmation")
	ErrInvalidInput         = errors.New("invalid desktop control input")
	ErrUnknownAction        = errors.New("unknown desktop control capability")
)

// Config holds normalized runtime settings for the desktop-control plugin.
type Config struct {
	Backend              string   `json:"backend"`
	ForegroundPolicy     string   `json:"foreground_policy"`
	Mode                 string   `json:"mode"`
	BlockedShortcuts     []string `json:"blocked_shortcuts"`
	CuaCommand           string   `json:"cua_command"`
	UVXCommand           string   `json:"uvx_command"`
	PackageSpec          string   `json:"package_spec"`
	IdleTimeoutSec       int      `json:"idle_timeout_sec"`
	EscAbortCooldownSec  int      `json:"esc_abort_cooldown_sec"`
	TakeoverEnabled      bool     `json:"takeover_enabled"`
	TakeoverCooldownSec  int      `json:"takeover_cooldown_sec"`
	HighRiskGuard        bool     `json:"high_risk_guard"`
	ConfirmOnNewlineType bool     `json:"confirm_on_newline_type"`
	ExcludedApps         []string `json:"excluded_apps"`
}

// DefaultConfig returns safe default settings for the desktop-control plugin.
func DefaultConfig() Config {
	return Config{
		Backend:              BackendAuto,
		ForegroundPolicy:     ForegroundPolicyAutoHold,
		Mode:                 ModeInteractive,
		BlockedShortcuts:     parseBlockedShortcuts(DefaultBlockedShortcuts),
		CuaCommand:           DefaultCuaCommand,
		UVXCommand:           DefaultUVXCommand,
		PackageSpec:          DefaultPackageSpec,
		IdleTimeoutSec:       DefaultIdleTimeoutSec,
		EscAbortCooldownSec:  DefaultEscAbortCooldownSec,
		TakeoverEnabled:      true,
		TakeoverCooldownSec:  DefaultTakeoverCooldownSec,
		HighRiskGuard:        true,
		ConfirmOnNewlineType: true,
		ExcludedApps:         parseStringList(DefaultExcludedApps),
	}
}

// ParseConfig overlays persisted plugin KV values onto DefaultConfig.
func ParseConfig(values map[string]any) Config {
	cfg := DefaultConfig()
	if len(values) == 0 {
		return cfg
	}
	if rawBackend, ok := values["backend"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(rawBackend)) {
		case BackendAuto:
			cfg.Backend = BackendAuto
		case BackendCuaDriver, "cua":
			cfg.Backend = BackendCuaDriver
		case BackendWindowsMCP, "windows_mcp":
			cfg.Backend = BackendWindowsMCP
		}
	}
	if rawFP, ok := values["foreground_policy"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(rawFP)) {
		case ForegroundPolicyAutoHold:
			cfg.ForegroundPolicy = ForegroundPolicyAutoHold
		case ForegroundPolicyAlways:
			cfg.ForegroundPolicy = ForegroundPolicyAlways
		case ForegroundPolicyStrictBackground:
			cfg.ForegroundPolicy = ForegroundPolicyStrictBackground
		}
	}
	if rawMode, ok := values["mode"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(rawMode)) {
		case ModeReadOnly:
			cfg.Mode = ModeReadOnly
		case ModeInteractive:
			cfg.Mode = ModeInteractive
		}
	}
	if rawBlocked, exists := values["blocked_shortcuts"]; exists && rawBlocked != nil {
		switch v := rawBlocked.(type) {
		case string:
			cfg.BlockedShortcuts = parseBlockedShortcuts(v)
		case []string:
			cfg.BlockedShortcuts = normalizeBlockedShortcutList(v)
		case []any:
			parts := make([]string, 0, len(v))
			for _, item := range v {
				if s, ok := item.(string); ok {
					parts = append(parts, s)
				}
			}
			cfg.BlockedShortcuts = normalizeBlockedShortcutList(parts)
		}
	}
	if rawCua, ok := values["cua_command"].(string); ok && strings.TrimSpace(rawCua) != "" {
		cfg.CuaCommand = strings.TrimSpace(rawCua)
	}
	if rawUVX, ok := values["uvx_command"].(string); ok && strings.TrimSpace(rawUVX) != "" {
		cfg.UVXCommand = strings.TrimSpace(rawUVX)
	}
	if rawPkg, ok := values["package_spec"].(string); ok {
		pkg := strings.TrimSpace(rawPkg)
		// Normalize legacy bare default "windows-mcp" to DefaultPackageSpec so saved settings still pick up the minimum version floor.
		if pkg != "" && !strings.EqualFold(pkg, "windows-mcp") {
			cfg.PackageSpec = pkg
		}
	}
	if rawIdle, exists := values["idle_timeout_sec"]; exists && rawIdle != nil {
		if n, ok := coerceInt(rawIdle); ok && n >= 0 {
			if n > 3600 {
				n = 3600
			}
			cfg.IdleTimeoutSec = n
		}
	}
	if rawEscCD, exists := values["esc_abort_cooldown_sec"]; exists && rawEscCD != nil {
		if n, ok := coerceInt(rawEscCD); ok && n >= 0 {
			if n > 300 {
				n = 300
			}
			cfg.EscAbortCooldownSec = n
		}
	}
	if rawTakeover, exists := values["takeover_enabled"]; exists && rawTakeover != nil {
		if b, ok := coerceBool(rawTakeover); ok {
			cfg.TakeoverEnabled = b
		}
	}
	if rawTakeoverCD, exists := values["takeover_cooldown_sec"]; exists && rawTakeoverCD != nil {
		if n, ok := coerceInt(rawTakeoverCD); ok && n >= 0 {
			if n > 300 {
				n = 300
			}
			cfg.TakeoverCooldownSec = n
		}
	}
	if rawHighRisk, exists := values["high_risk_guard"]; exists && rawHighRisk != nil {
		if b, ok := coerceBool(rawHighRisk); ok {
			cfg.HighRiskGuard = b
		}
	}
	if rawNewline, exists := values["confirm_on_newline_type"]; exists && rawNewline != nil {
		if b, ok := coerceBool(rawNewline); ok {
			cfg.ConfirmOnNewlineType = b
		}
	}
	if rawExcluded, exists := values["excluded_apps"]; exists && rawExcluded != nil {
		switch v := rawExcluded.(type) {
		case string:
			cfg.ExcludedApps = parseStringList(v)
		case []string:
			cfg.ExcludedApps = normalizeStringList(v)
		case []any:
			parts := make([]string, 0, len(v))
			for _, item := range v {
				if s, ok := item.(string); ok {
					parts = append(parts, s)
				}
			}
			cfg.ExcludedApps = normalizeStringList(parts)
		}
	}
	return cfg
}

// DriverInfo describes the active OS backend and its health state.
type DriverInfo struct {
	Platform  string `json:"platform"`
	Backend   string `json:"backend"`
	Supported bool   `json:"supported"`
	Running   bool   `json:"running"`
	Version   string `json:"version,omitempty"`
	Command   string `json:"command,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// ImageBlock carries an image returned by a desktop backend (materialized to disk by agentcli).
type ImageBlock struct {
	MimeType   string `json:"mime_type"`
	DataBase64 string `json:"data_base64"`
}

// CallResult is the normalized OS-neutral payload returned by Driver.Invoke.
type CallResult struct {
	Platform    string                       `json:"platform"`
	Backend     string                       `json:"backend"`
	Action      string                       `json:"action"`
	Text        string                       `json:"text,omitempty"`
	Data        map[string]any               `json:"data,omitempty"`
	Images      []ImageBlock                 `json:"images,omitempty"`
	VisualGuard *decision.ScreenGuardVerdict `json:"visual_guard,omitempty"`
	IsError     bool                         `json:"is_error,omitempty"`
}

// Driver abstracts OS-specific desktop automation backends behind a single cross-platform contract.
// Supports both trycua/cua (cua-driver, cross-platform with background delivery) and
// CursorTouch/Windows-MCP (Windows fallback) without changing upper safety policies or CLI contracts.
type Driver interface {
	Platform() string
	BackendName() string
	Info(ctx context.Context) DriverInfo
	Invoke(ctx context.Context, action string, payload map[string]any) (*CallResult, error)
	TestConnection(ctx context.Context, override *Config) (DriverInfo, string, error)
	Close(ctx context.Context) error
}

// IsMutatingAction reports whether action + payload modifies desktop state and must be
// rejected when the plugin is configured in read_only mode.
func IsMutatingAction(action string, payload map[string]any) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "status", "displays", "windows", "snapshot", "screenshot", "visual_check", "wait", "guide", "find_target":
		return false
	case "clipboard":
		mode := strings.ToLower(strings.TrimSpace(payloadString(payload, "mode")))
		return mode == "set"
	case "app", "click", "type", "scroll", "move", "shortcut", "multi_select", "multi_edit", "steps":
		return true
	default:
		return true
	}
}

// NormalizeShortcut canonicalizes a keyboard shortcut expression so ordering, spacing,
// casing, and modifier aliases compare consistently (e.g. "Alt + F4" == "f4+alt").
func NormalizeShortcut(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	replacer := strings.NewReplacer(" ", "", "_", "", "-", "+")
	parts := strings.Split(strings.ToLower(replacer.Replace(trimmed)), "+")
	seen := make(map[string]struct{}, len(parts))
	canonical := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		tok := canonicalKeyToken(part)
		if _, dup := seen[tok]; dup {
			continue
		}
		seen[tok] = struct{}{}
		canonical = append(canonical, tok)
	}
	sort.Strings(canonical)
	return strings.Join(canonical, "+")
}

func canonicalKeyToken(tok string) string {
	switch tok {
	case "control", "lctrl", "rctrl":
		return "ctrl"
	case "menu", "option", "lalt", "ralt":
		return "alt"
	case "windows", "super", "meta", "cmd", "command", "lwin", "rwin":
		return "win"
	case "delete":
		return "del"
	case "escape":
		return "esc"
	case "return":
		return "enter"
	case "lshift", "rshift":
		return "shift"
	default:
		return tok
	}
}

func parseStringList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return normalizeStringList(strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	}))
}

func normalizeStringList(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		norm := strings.ToLower(strings.TrimSpace(item))
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

func parseBlockedShortcuts(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return normalizeBlockedShortcutList(strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	}))
}

func normalizeBlockedShortcutList(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		norm := NormalizeShortcut(item)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

// CheckBlockedShortcut returns an ErrBlockedShortcut error if raw matches any blocked shortcut.
func CheckBlockedShortcut(raw string, blocked []string) error {
	norm := NormalizeShortcut(raw)
	if norm == "" {
		return nil
	}
	for _, b := range blocked {
		if NormalizeShortcut(b) == norm {
			return fmt.Errorf("%w: %q matches blocked policy %q", ErrBlockedShortcut, raw, b)
		}
	}
	return nil
}

// allowedBatchStepTools restricts batch execution ("steps") strictly to GUI input actions,
// preventing callers from invoking shell, browser, process-kill, or config-mutation tools.
var allowedBatchStepTools = map[string]struct{}{
	"click":        {},
	"double_click": {},
	"right_click":  {},
	"set_value":    {},
	"type_text":    {},
	"press_key":    {},
	"hotkey":       {},
	"scroll":       {},
	"drag":         {},
	"move_cursor":  {},
}

// ValidateBatchSteps enforces Astrorder's GUI tool allowlist and blocked-shortcut safety policy
// across every step in a "steps" batch payload before handing it to any desktop driver.
func ValidateBatchSteps(rawSteps any, blocked []string) ([]map[string]any, error) {
	arr, err := coerceJSONArray(rawSteps, "steps")
	if err != nil {
		return nil, err
	}
	if len(arr) == 0 {
		return nil, fmt.Errorf("%w: steps must be a non-empty array", ErrInvalidInput)
	}
	if len(arr) > 64 {
		return nil, fmt.Errorf("%w: steps exceeds maximum batch length of 64 (got %d)", ErrInvalidInput, len(arr))
	}

	normalized := make([]map[string]any, 0, len(arr))
	for i, item := range arr {
		stepMap, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: step[%d] must be an object", ErrInvalidInput, i)
		}
		toolName, toolArgs, isCheckOnly, err := inspectBatchStep(stepMap)
		if err != nil {
			return nil, fmt.Errorf("%w: step[%d]: %v", ErrInvalidInput, i, err)
		}
		if !isCheckOnly {
			if _, allowed := allowedBatchStepTools[toolName]; !allowed {
				return nil, fmt.Errorf("%w: step[%d] tool %q is not permitted in desktop steps", ErrInvalidInput, i, toolName)
			}
			if err := checkBatchStepShortcut(toolName, toolArgs, blocked); err != nil {
				return nil, fmt.Errorf("step[%d]: %w", i, err)
			}
		}
		normalized = append(normalized, stepMap)
	}
	return normalized, nil
}

func inspectBatchStep(step map[string]any) (toolName string, toolArgs map[string]any, isCheckOnly bool, err error) {
	if rawTool, ok := step["tool"].(string); ok && strings.TrimSpace(rawTool) != "" {
		toolName = strings.ToLower(strings.TrimSpace(rawTool))
		if args, ok := step["args"].(map[string]any); ok {
			return toolName, args, false, nil
		}
		return toolName, step, false, nil
	}
	// Shorthand form supported by cua-driver run_steps: {"click": {...args}}
	for k, v := range step {
		lk := strings.ToLower(strings.TrimSpace(k))
		switch lk {
		case "wait_for", "expect", "timeout_ms":
			continue
		}
		if m, ok := v.(map[string]any); ok {
			return lk, m, false, nil
		}
		return lk, nil, false, fmt.Errorf("unexpected shorthand field %q (expected object)", k)
	}
	if _, hasWait := step["wait_for"]; hasWait {
		return "", nil, true, nil
	}
	if _, hasExpect := step["expect"]; hasExpect {
		return "", nil, true, nil
	}
	return "", nil, false, errors.New("missing tool name")
}

func checkBatchStepShortcut(toolName string, args map[string]any, blocked []string) error {
	if len(blocked) == 0 || args == nil {
		return nil
	}
	switch toolName {
	case "hotkey":
		keys := extractAnyStrings(args["keys"])
		if len(keys) == 0 {
			if s := payloadString(args, "shortcut", "keys"); s != "" {
				return CheckBlockedShortcut(s, blocked)
			}
			return nil
		}
		return CheckBlockedShortcut(strings.Join(keys, "+"), blocked)
	case "press_key":
		key := payloadString(args, "key")
		mods := extractAnyStrings(args["modifiers"])
		if key == "" {
			return nil
		}
		combo := append(mods, key)
		return CheckBlockedShortcut(strings.Join(combo, "+"), blocked)
	}
	return nil
}

func extractAnyStrings(raw any) []string {
	switch v := raw.(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, s := range v {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, t)
				}
			}
		}
		return out
	case string:
		if t := strings.TrimSpace(v); t != "" {
			return []string{t}
		}
	}
	return nil
}

// Flexible payload coercion helpers so both typed JSON (--json) and string CLI flags (--param / --flag) work cleanly.

func payloadString(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		raw, ok := payload[key]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case json.Number:
			if s := strings.TrimSpace(v.String()); s != "" {
				return s
			}
		}
	}
	return ""
}

func payloadRawString(payload map[string]any, key string) (string, bool) {
	raw, ok := payload[key]
	if !ok || raw == nil {
		return "", false
	}
	if s, ok := raw.(string); ok {
		return s, true
	}
	return fmt.Sprint(raw), true
}

func coerceBool(raw any) (bool, bool) {
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		return b, err == nil
	case int:
		return v != 0, true
	case int64:
		return v != 0, true
	case float64:
		return v != 0, true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n != 0, true
		}
	}
	return false, false
}

func coerceInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n), true
		}
		if f, err := v.Float64(); err == nil {
			return int(f), true
		}
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		if n, err := strconv.Atoi(s); err == nil {
			return n, true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int(f), true
		}
	}
	return 0, false
}

func coerceFloat(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	}
	return 0, false
}

func coerceIntSlice(raw any) ([]int, bool) {
	switch v := raw.(type) {
	case []int:
		return append([]int(nil), v...), true
	case []any:
		out := make([]int, 0, len(v))
		for _, item := range v {
			n, ok := coerceInt(item)
			if !ok {
				return nil, false
			}
			out = append(out, n)
		}
		return out, true
	case int, int64, float64, json.Number:
		if n, ok := coerceInt(v); ok {
			return []int{n}, true
		}
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, false
		}
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			var parsed []int
			if err := json.Unmarshal([]byte(s), &parsed); err == nil {
				return parsed, true
			}
			s = strings.TrimSpace(s[1 : len(s)-1])
		}
		if s == "" {
			return nil, false
		}
		parts := strings.Split(s, ",")
		out := make([]int, 0, len(parts))
		for _, p := range parts {
			n, ok := coerceInt(p)
			if !ok {
				return nil, false
			}
			out = append(out, n)
		}
		return out, true
	}
	return nil, false
}

func coerceIntPair(raw any) ([]int, error) {
	nums, ok := coerceIntSlice(raw)
	if !ok || len(nums) != 2 {
		return nil, fmt.Errorf("%w: expected 2-element integer coordinates [x, y], got %v", ErrInvalidInput, raw)
	}
	return nums, nil
}

func coerceIntQuad(raw any) ([]int, error) {
	nums, ok := coerceIntSlice(raw)
	if !ok || len(nums) != 4 {
		return nil, fmt.Errorf("%w: expected 4-element integer region [left, top, right, bottom], got %v", ErrInvalidInput, raw)
	}
	if nums[2] <= nums[0] || nums[3] <= nums[1] {
		return nil, fmt.Errorf("%w: region requires right > left and bottom > top, got %v", ErrInvalidInput, nums)
	}
	return nums, nil
}

func coerceJSONArray(raw any, field string) ([]any, error) {
	switch v := raw.(type) {
	case []any:
		return v, nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil, nil
		}
		var parsed []any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
			return nil, fmt.Errorf("%w: %s must be a JSON array: %v", ErrInvalidInput, field, err)
		}
		return parsed, nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("%w: %s must be an array", ErrInvalidInput, field)
		}
		var parsed []any
		if err := json.Unmarshal(b, &parsed); err != nil {
			return nil, fmt.Errorf("%w: %s must be an array", ErrInvalidInput, field)
		}
		return parsed, nil
	}
}
